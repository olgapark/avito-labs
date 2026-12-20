package retry

import (
	"context"
	"log/slog"
	"math"
	"math/rand/v2"
	"time"
)

type Config struct {
	MaxAttempts int
	Initial     time.Duration
	Max         time.Duration
	Multiplier  float64
	Jitter      float64
}

type Retrier struct {
	cfg    Config
	logger *slog.Logger
}

func New(cfg Config, logger *slog.Logger) *Retrier {
	return &Retrier{cfg: cfg, logger: logger}
}

func (r *Retrier) Do(ctx context.Context, call func(context.Context) error, classify func(error) (bool, *time.Duration)) error {
	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := call(ctx)
		if err == nil || attempt >= r.cfg.MaxAttempts {
			return err
		}
		retryable, after := classify(err)
		if !retryable || ctx.Err() != nil {
			return err
		}
		var delay time.Duration
		if after != nil {
			delay = *after
		} else {
			delay = r.cfg.delay(attempt-1, rand.Float64()) //nolint:gosec
		}
		if deadline, ok := ctx.Deadline(); ok && delay >= time.Until(deadline) {
			return err
		}
		r.logger.WarnContext(ctx, "retry outgoing call", "attempt", attempt, "delay", delay, "error", err)
		if err := wait(ctx, delay); err != nil {
			return err
		}
	}
}

func (c Config) delay(attempt int, random float64) time.Duration {
	base := min(float64(c.Max), float64(c.Initial)*math.Pow(c.Multiplier, float64(attempt)))
	delay := base * (1 + c.Jitter*(2*random-1))
	if delay >= float64(c.Max) {
		return c.Max
	}
	return time.Duration(delay)
}

func wait(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
