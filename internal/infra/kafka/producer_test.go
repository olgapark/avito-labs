package kafka

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/mock/gomock"

	"github.com/olgapark/avito-labs/internal/infra/retry"
)

func TestProducer_Publish(t *testing.T) {
	tests := []struct {
		name        string
		results     []error
		wantErr     error
		wantElapsed time.Duration
	}{
		{"transient broker errors retry", []error{kerr.RequestTimedOut, kerr.LeaderNotAvailable, nil}, nil, 300 * time.Millisecond},
		{"permanent broker error stops", []error{kerr.TopicAuthorizationFailed}, kerr.TopicAuthorizationFailed, 0},
		{"transient errors respect attempt cap", []error{kerr.RequestTimedOut, kerr.RequestTimedOut, kerr.RequestTimedOut}, kerr.RequestTimedOut, 300 * time.Millisecond},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client := NewMockproducerClient(gomock.NewController(t))
				retrier := retry.New(
					retry.Config{MaxAttempts: 3, Initial: 100 * time.Millisecond, Max: time.Second, Multiplier: 2},
					slog.New(slog.NewTextHandler(io.Discard, nil)),
				)
				producer, err := NewProducer(client, time.Second, retrier,
					tracenoop.NewTracerProvider().Tracer("test"), noop.NewMeterProvider().Meter("test"))
				require.NoError(t, err)
				record := &kgo.Record{Topic: "trip.events.v1", Key: []byte("trip-id"), Value: []byte("event")}
				expected := make([]any, 0, len(tt.results))
				for _, result := range tt.results {
					call := client.EXPECT().Produce(gomock.Any(), gomock.Any(), gomock.Any()).
						Do(func(_ context.Context, attempt *kgo.Record, complete func(*kgo.Record, error)) {
							assert.Equal(t, record, attempt)
							complete(attempt, result)
						})
					expected = append(expected, call)
				}
				gomock.InOrder(expected...)
				started := time.Now()

				err = producer.Publish(t.Context(), record)

				assert.ErrorIs(t, err, tt.wantErr)
				assert.Equal(t, tt.wantElapsed, time.Since(started))
			})
		})
	}
}
