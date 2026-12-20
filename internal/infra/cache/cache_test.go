package cache_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric/noop"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"

	"github.com/olgapark/avito-labs/internal/domain/trip"
	"github.com/olgapark/avito-labs/internal/infra/cache"
	"github.com/olgapark/avito-labs/internal/model"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func TestCache_Fetch(t *testing.T) {
	id := uuid.New()
	active := model.Trip{ID: id, Status: trip.StatusActive}
	completed := model.Trip{ID: id, Status: trip.StatusCompleted}
	tests := []struct {
		name       string
		warm       bool
		invalidate bool
		want       model.Trip
	}{
		{name: "промах загружает поездку", want: active},
		{name: "попадание возвращает запись без запроса", warm: true, want: active},
		{name: "после инвалидации читается обновлённая поездка", warm: true, invalidate: true, want: completed},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			repo := NewMockrepository(gomock.NewController(t))
			tripCache := newCache(t, repo, 4, 4)
			if tt.warm {
				repo.EXPECT().Fetch(ctx, id).Return(active, nil)
				_, err := tripCache.Fetch(ctx, id)
				require.NoError(t, err)
			}
			if tt.invalidate {
				tripCache.Invalidate(ctx, id)
			}
			if !tt.warm || tt.invalidate {
				repo.EXPECT().Fetch(ctx, id).Return(tt.want, nil)
			}

			got, err := tripCache.Fetch(ctx, id)

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestCache_TTL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		repo := NewMockrepository(gomock.NewController(t))
		tripCache := newCache(t, repo, 2, 1)
		first, second := model.Trip{ID: uuid.New()}, model.Trip{ID: uuid.New()}
		go tripCache.Run(ctx)
		synctest.Wait()
		gomock.InOrder(
			repo.EXPECT().Fetch(ctx, first.ID).Return(first, nil),
			repo.EXPECT().Fetch(ctx, second.ID).Return(second, nil),
			repo.EXPECT().Fetch(ctx, first.ID).Return(first, nil),
		)
		_, err := tripCache.Fetch(ctx, first.ID)
		require.NoError(t, err)
		_, err = tripCache.Fetch(ctx, second.ID)
		require.NoError(t, err)

		<-time.After(time.Minute)
		synctest.Wait()

		assert.Zero(t, tripCache.Size())
		got, err := tripCache.Fetch(ctx, first.ID)
		require.NoError(t, err)
		assert.Equal(t, first, got)
	})
}

func TestCache_EvictsLeastRecentlyUsed(t *testing.T) {
	ctx := t.Context()
	repo := NewMockrepository(gomock.NewController(t))
	tripCache := newCache(t, repo, 2, 1)
	first, second, third := model.Trip{ID: uuid.New()}, model.Trip{ID: uuid.New()}, model.Trip{ID: uuid.New()}
	gomock.InOrder(
		repo.EXPECT().Fetch(ctx, first.ID).Return(first, nil),
		repo.EXPECT().Fetch(ctx, second.ID).Return(second, nil),
		repo.EXPECT().Fetch(ctx, third.ID).Return(third, nil),
		repo.EXPECT().Fetch(ctx, second.ID).Return(second, nil),
	)

	for _, want := range []model.Trip{first, second, first, third, first, second} {
		got, err := tripCache.Fetch(ctx, want.ID)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
	assert.EqualValues(t, 2, tripCache.Size())
}

func TestCache_FetchConcurrent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const readers = 100
		ctx := t.Context()
		want := model.Trip{ID: uuid.New(), Status: trip.StatusActive}
		repo := NewMockrepository(gomock.NewController(t))
		tripCache := newCache(t, repo, 4, 4)
		started, release := make(chan struct{}), make(chan struct{})
		repo.EXPECT().Fetch(ctx, want.ID).DoAndReturn(func(context.Context, uuid.UUID) (model.Trip, error) {
			close(started)
			<-release
			return want, nil
		})
		type result struct {
			trip model.Trip
			err  error
		}
		results := make(chan result, readers)
		for range readers {
			go func() {
				got, err := tripCache.Fetch(ctx, want.ID)
				results <- result{trip: got, err: err}
			}()
		}
		<-started
		synctest.Wait()
		close(release)

		for range readers {
			got := <-results
			assert.NoError(t, got.err)
			assert.Equal(t, want, got.trip)
		}
	})
}

func newCache(t *testing.T, repo *Mockrepository, capacity, shards int) *cache.Cache {
	t.Helper()
	tripCache, err := cache.New(cache.Config{TTL: time.Minute, MaxEntries: capacity, Shards: shards}, repo, time.Now,
		noop.NewMeterProvider().Meter("test"))
	require.NoError(t, err)
	return tripCache
}
