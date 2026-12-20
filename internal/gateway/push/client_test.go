package push

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric/noop"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	pushv1 "github.com/olgapark/avito-labs/internal/generated/push/v1"
	"github.com/olgapark/avito-labs/internal/infra/ratelimit"
	"github.com/olgapark/avito-labs/internal/infra/retry"
)

func TestClient_RequestPosition(t *testing.T) {
	tests := []struct {
		name        string
		firstCode   codes.Code
		trailer     string
		total       time.Duration
		burst       int
		wantCode    codes.Code
		wantLimited bool
		wantCalls   []time.Duration
		wantElapsed time.Duration
	}{
		{
			name: "unavailable repeats with backoff", firstCode: codes.Unavailable,
			total: time.Second, burst: 3, wantCode: codes.OK,
			wantCalls: []time.Duration{0, 100 * time.Millisecond}, wantElapsed: 100 * time.Millisecond,
		},
		{
			name: "timed out attempt leaves time to retry", firstCode: codes.DeadlineExceeded,
			total: time.Second, burst: 3, wantCode: codes.OK,
			wantCalls: []time.Duration{0, 300 * time.Millisecond}, wantElapsed: 300 * time.Millisecond,
		},
		{
			name: "total deadline stops the in-flight call", firstCode: codes.DeadlineExceeded,
			total: 150 * time.Millisecond, burst: 3, wantCode: codes.DeadlineExceeded,
			wantCalls: []time.Duration{0}, wantElapsed: 150 * time.Millisecond,
		},
		{
			name: "server delay overrides backoff", firstCode: codes.ResourceExhausted, trailer: "1",
			total: 2 * time.Second, burst: 3, wantCode: codes.OK,
			wantCalls: []time.Duration{0, time.Second}, wantElapsed: time.Second,
		},
		{
			name: "server delay exceeds budget", firstCode: codes.ResourceExhausted, trailer: "2",
			total: time.Second, burst: 3, wantCode: codes.ResourceExhausted, wantCalls: []time.Duration{0},
		},
		{
			name: "invalid argument stops immediately", firstCode: codes.InvalidArgument,
			total: time.Second, burst: 3, wantCode: codes.InvalidArgument, wantCalls: []time.Duration{0},
		},
		{
			name: "retry also consumes a token", firstCode: codes.Unavailable,
			total: time.Second, burst: 1, wantCode: codes.Unknown, wantLimited: true,
			wantCalls: []time.Duration{0}, wantElapsed: 100 * time.Millisecond,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				meter := noop.NewMeterProvider().Meter("test")
				duration, err := meter.Float64Histogram("duration")
				require.NoError(t, err)
				decisions, err := meter.Int64Counter("decisions")
				require.NoError(t, err)
				service := NewMockPushServiceClient(gomock.NewController(t))
				client := Client{
					service: service, timeout: tt.total, attemptTimeout: 200 * time.Millisecond,
					retry: retry.New(
						retry.Config{MaxAttempts: 3, Initial: 100 * time.Millisecond, Max: 2 * time.Second, Multiplier: 2},
						slog.New(slog.NewTextHandler(io.Discard, nil)),
					),
					limiter: ratelimit.New(1, tt.burst, time.Now), duration: duration, decisions: decisions,
				}
				started := time.Now()
				var calls []time.Duration
				var requestID string
				service.EXPECT().SendPush(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
					DoAndReturn(func(ctx context.Context, request *pushv1.SendPushRequest, opts ...grpc.CallOption) (*pushv1.SendPushResponse, error) {
						calls = append(calls, time.Since(started))
						if len(calls) > 1 {
							assert.Equal(t, requestID, request.GetRequestId())
							return &pushv1.SendPushResponse{}, nil
						}
						requestID = request.GetRequestId()
						assert.NotEmpty(t, requestID)
						if tt.firstCode == codes.DeadlineExceeded {
							<-ctx.Done()
							return nil, status.FromContextError(ctx.Err()).Err()
						}
						if tt.trailer != "" {
							trailer := opts[1].(grpc.TrailerCallOption)
							*trailer.TrailerAddr = metadata.Pairs("retry-after", tt.trailer)
						}
						return nil, status.Error(tt.firstCode, "push failed")
					}).Times(len(tt.wantCalls))

				err = client.RequestPosition(t.Context(), uuid.New(), uuid.New())

				assert.Equal(t, tt.wantCode, status.Code(err))
				assert.Equal(t, tt.wantLimited, errors.Is(err, errRateLimited))
				assert.Equal(t, tt.wantCalls, calls)
				assert.Equal(t, tt.wantElapsed, time.Since(started))
			})
		})
	}
}
