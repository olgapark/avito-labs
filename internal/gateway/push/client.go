package push

//go:generate go tool mockgen -destination client_mocks_test.go -package push github.com/olgapark/avito-labs/internal/generated/push/v1 PushServiceClient

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	pushv1 "github.com/olgapark/avito-labs/internal/generated/push/v1"
	"github.com/olgapark/avito-labs/internal/infra/ratelimit"
	"github.com/olgapark/avito-labs/internal/infra/retry"
)

var errRateLimited = errors.New("push rate limit reached")

type Client struct {
	conn           *grpc.ClientConn
	service        pushv1.PushServiceClient
	timeout        time.Duration
	attemptTimeout time.Duration
	duration       metric.Float64Histogram
	retry          *retry.Retrier
	limiter        *ratelimit.Bucket
	decisions      metric.Int64Counter
}

func New(addr string, timeout, attemptTimeout time.Duration, retrier *retry.Retrier, limiter *ratelimit.Bucket, traces trace.TracerProvider, meter metric.Meter) (*Client, error) {
	duration, err := meter.Float64Histogram("rpc.client.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("create push gRPC histogram: %w", err)
	}
	decisions, err := meter.Int64Counter("tripgo.ratelimit.decisions")
	if err != nil {
		return nil, fmt.Errorf("create rate limit decisions counter: %w", err)
	}
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithDisableRetry(),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler(
			otelgrpc.WithTracerProvider(traces), otelgrpc.WithPropagators(propagation.TraceContext{}),
			otelgrpc.WithMeterProvider(noop.NewMeterProvider()),
		)))
	if err != nil {
		return nil, fmt.Errorf("create push gRPC client: %w", err)
	}
	return &Client{
		conn: conn, service: pushv1.NewPushServiceClient(conn), timeout: timeout, attemptTimeout: attemptTimeout,
		duration: duration, retry: retrier, limiter: limiter, decisions: decisions,
	}, nil
}

func (c *Client) RequestPosition(ctx context.Context, tripID, driverID uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	request := &pushv1.SendPushRequest{
		RequestId: uuid.NewString(), RecipientId: driverID.String(), Kind: pushv1.PushKind_PUSH_KIND_REQUEST_POSITION,
		Data: map[string]string{"trip_id": tripID.String()},
	}
	var headers, trailers metadata.MD
	err := c.retry.Do(ctx, func(ctx context.Context) error {
		allowed := c.limiter.Allow()
		result := "allowed"
		if !allowed {
			result = "rejected"
		}
		c.decisions.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
		if !allowed {
			return errRateLimited
		}
		attemptCtx, cancel := context.WithTimeout(ctx, c.attemptTimeout)
		defer cancel()
		started := time.Now()
		headers, trailers = nil, nil
		_, err := c.service.SendPush(attemptCtx, request, grpc.Header(&headers), grpc.Trailer(&trailers))
		c.duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(
			attribute.String("rpc.method", pushv1.PushService_SendPush_FullMethodName),
			attribute.Int("rpc.grpc.status_code", int(status.Code(err))),
		))
		return err
	}, func(err error) (bool, *time.Duration) {
		switch status.Code(err) {
		case codes.ResourceExhausted:
			return true, retryAfter(headers, trailers)
		case codes.Unavailable, codes.DeadlineExceeded:
			return true, nil
		default:
			return false, nil
		}
	})
	if err != nil {
		return fmt.Errorf("send push: %w", err)
	}
	return nil
}

func (c *Client) Close() error { return c.conn.Close() }
