package retry

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestConfig_Delay(t *testing.T) {
	cfg := Config{Initial: 100 * time.Millisecond, Max: 500 * time.Millisecond, Multiplier: 2, Jitter: 0.2}
	tests := []struct {
		name   string
		random float64
		want   []time.Duration
	}{
		{"экспоненциальный рост с потолком", 0.5, []time.Duration{100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond, 500 * time.Millisecond}},
		{"нижняя граница jitter", 0, []time.Duration{80 * time.Millisecond, 160 * time.Millisecond, 320 * time.Millisecond, 400 * time.Millisecond}},
		{"верхняя граница jitter", 1, []time.Duration{120 * time.Millisecond, 240 * time.Millisecond, 480 * time.Millisecond, 500 * time.Millisecond}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for attempt, want := range tt.want {
				assert.Equal(t, want, cfg.delay(attempt, tt.random))
			}
		})
	}
}

func TestRetrier_Do(t *testing.T) {
	callErr := errors.New("call failed")
	tests := []struct {
		name      string
		retryable bool
		wantErr   error
	}{
		{"отмена контекста прерывает ожидание", true, context.Canceled},
		{"постоянная ошибка не повторяется", false, callErr},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				r := New(Config{MaxAttempts: 3, Initial: time.Second, Max: time.Minute, Multiplier: 2, Jitter: 0.2},
					slog.New(slog.NewTextHandler(io.Discard, nil)))
				started := time.Now()
				calls := 0
				done := make(chan error, 1)
				go func() {
					done <- r.Do(ctx, func(context.Context) error {
						calls++
						return callErr
					}, func(error) (bool, *time.Duration) { return tt.retryable, nil })
				}()
				synctest.Wait()
				if tt.retryable {
					assert.Empty(t, done)
					cancel()
				}
				assert.ErrorIs(t, <-done, tt.wantErr)
				assert.Equal(t, 1, calls)
				assert.Zero(t, time.Since(started))
			})
		})
	}
}
