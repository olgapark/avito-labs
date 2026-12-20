package ratelimit_test

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/olgapark/avito-labs/internal/infra/ratelimit"
)

func TestBucket_Allow(t *testing.T) {
	tests := []struct {
		name  string
		burst int
		step  time.Duration
		want  []int
	}{
		{"за секунду добавляется десять токенов", 1, 100 * time.Millisecond, []int{1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1}},
		{"burst пропускает несколько запросов сразу", 3, 10 * time.Millisecond, []int{3, 0}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := time.Date(2026, time.November, 19, 9, 0, 0, 0, time.UTC)
			bucket := ratelimit.New(10, tt.burst, func() time.Time { return now })
			for _, want := range tt.want {
				allowed := 0
				for range tt.burst + 1 {
					if bucket.Allow() {
						allowed++
					}
				}
				assert.Equal(t, want, allowed)
				now = now.Add(tt.step)
			}
		})
	}
}

func TestBucket_AllowConcurrent(t *testing.T) {
	const burst = 10
	now := time.Date(2026, time.November, 19, 9, 0, 0, 0, time.UTC)
	bucket := ratelimit.New(10, burst, func() time.Time { return now })
	start := make(chan struct{})
	var workers sync.WaitGroup
	var allowed atomic.Int64
	for range 100 {
		workers.Go(func() {
			<-start
			if bucket.Allow() {
				allowed.Add(1)
			}
		})
	}
	close(start)
	workers.Wait()
	assert.EqualValues(t, burst, allowed.Load())
}
