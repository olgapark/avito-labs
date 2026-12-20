package cache

import (
	"container/list"
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/olgapark/avito-labs/internal/model"
)

type shard struct {
	mu       sync.Mutex
	items    map[uuid.UUID]*list.Element
	lru      list.List
	pending  map[uuid.UUID]*flight
	capacity int
}

type entry struct {
	id        uuid.UUID
	trip      model.Trip
	expiresAt time.Time
}

type flight struct {
	done  chan struct{}
	trip  model.Trip
	err   error
	retry bool
}

func (c *Cache) lookup(ctx context.Context, s *shard, id uuid.UUID) (model.Trip, *flight, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if item := s.items[id]; item != nil {
		value := item.Value.(entry)
		if c.now().Before(value.expiresAt) {
			s.lru.MoveToFront(item)
			c.requests.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "hit")))
			return value.trip, nil, false
		}
		c.remove(ctx, s, item, "expired")
	}
	c.requests.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "miss")))
	if call := s.pending[id]; call != nil {
		return model.Trip{}, call, false
	}
	call := &flight{done: make(chan struct{})}
	s.pending[id] = call
	return model.Trip{}, call, true
}

func (c *Cache) load(ctx context.Context, s *shard, id uuid.UUID, call *flight) {
	call.trip, call.err = c.repo.Fetch(ctx, id)
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pending, id)
	if call.err != nil && ctx.Err() != nil {
		call.retry = true
	}
	if !call.retry && call.err == nil {
		if len(s.items) == s.capacity {
			c.remove(ctx, s, s.lru.Back(), "capacity")
		}
		s.items[id] = s.lru.PushFront(entry{id: id, trip: call.trip, expiresAt: c.now().Add(c.ttl)})
		c.size.Add(1)
	}
	close(call.done)
}

func (c *Cache) expire(ctx context.Context) {
	now := c.now()
	for i := range c.shards {
		s := &c.shards[i]
		s.mu.Lock()
		for _, item := range s.items {
			if !now.Before(item.Value.(entry).expiresAt) {
				c.remove(ctx, s, item, "expired")
			}
		}
		s.mu.Unlock()
	}
}

func (c *Cache) remove(ctx context.Context, s *shard, item *list.Element, reason string) {
	delete(s.items, item.Value.(entry).id)
	s.lru.Remove(item)
	c.size.Add(-1)
	c.evictions.Add(ctx, 1, metric.WithAttributes(attribute.String("reason", reason)))
}
