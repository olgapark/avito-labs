package cache

import (
	"container/list"
	"context"
	"fmt"
	"hash/maphash"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/metric"

	"github.com/olgapark/avito-labs/internal/model"
)

type Config struct {
	TTL        time.Duration
	MaxEntries int
	Shards     int
}

type Cache struct {
	repo      repository
	shards    []shard
	seed      maphash.Seed
	ttl       time.Duration
	now       func() time.Time
	size      atomic.Int64
	requests  metric.Int64Counter
	evictions metric.Int64Counter
}

func New(cfg Config, repo repository, now func() time.Time, meter metric.Meter) (*Cache, error) {
	requests, err := meter.Int64Counter("tripgo.cache.requests")
	if err != nil {
		return nil, fmt.Errorf("cache requests counter: %w", err)
	}
	evictions, err := meter.Int64Counter("tripgo.cache.evictions")
	if err != nil {
		return nil, fmt.Errorf("cache evictions counter: %w", err)
	}
	c := &Cache{
		repo: repo, shards: make([]shard, cfg.Shards), seed: maphash.MakeSeed(), ttl: cfg.TTL, now: now,
		requests: requests, evictions: evictions,
	}
	for i := range c.shards {
		capacity := cfg.MaxEntries / cfg.Shards
		if i < cfg.MaxEntries%cfg.Shards {
			capacity++
		}
		c.shards[i] = shard{
			items: make(map[uuid.UUID]*list.Element), pending: make(map[uuid.UUID]*flight), capacity: capacity,
		}
	}
	_, err = meter.Int64ObservableGauge("tripgo.cache.size", metric.WithInt64Callback(
		func(_ context.Context, observer metric.Int64Observer) error {
			observer.Observe(c.Size())
			return nil
		}))
	if err != nil {
		return nil, fmt.Errorf("cache size gauge: %w", err)
	}
	return c, nil
}

func (c *Cache) Size() int64 { return c.size.Load() }

func (c *Cache) Fetch(ctx context.Context, id uuid.UUID) (model.Trip, error) {
	s := c.shard(id)
	for ctx.Err() == nil {
		trip, call, load := c.lookup(ctx, s, id)
		if call == nil {
			return cloneTrip(trip), nil
		}
		if load {
			c.load(ctx, s, id, call)
		}
		select {
		case <-ctx.Done():
			return model.Trip{}, ctx.Err()
		case <-call.done:
			if !call.retry {
				return cloneTrip(call.trip), call.err
			}
		}
	}
	return model.Trip{}, ctx.Err()
}

func (c *Cache) Invalidate(ctx context.Context, id uuid.UUID) {
	s := c.shard(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	if item := s.items[id]; item != nil {
		c.remove(ctx, s, item, "invalidated")
	}
	if call := s.pending[id]; call != nil {
		call.retry = true
	}
}

func (c *Cache) Run(ctx context.Context) {
	ticker := time.NewTicker(c.ttl)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.expire(ctx)
		}
	}
}

func (c *Cache) shard(id uuid.UUID) *shard {
	return &c.shards[maphash.Bytes(c.seed, id[:])%uint64(len(c.shards))]
}

func cloneTrip(trip model.Trip) model.Trip {
	if trip.FinishedAt != nil {
		trip.FinishedAt = new(*trip.FinishedAt)
	}
	if trip.LastPositionAt != nil {
		trip.LastPositionAt = new(*trip.LastPositionAt)
	}
	return trip
}
