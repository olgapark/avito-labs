package push

import (
	"context"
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
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	pushv1 "github.com/olgapark/avito-labs/internal/generated/push/v1"
)

type Client struct {
	conn     *grpc.ClientConn
	service  pushv1.PushServiceClient
	timeout  time.Duration
	duration metric.Float64Histogram
}

func New(addr string, timeout time.Duration, traces trace.TracerProvider, meter metric.Meter) (*Client, error) {
	duration, err := meter.Float64Histogram("rpc.client.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("create push gRPC histogram: %w", err)
	}
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler(
			otelgrpc.WithTracerProvider(traces), otelgrpc.WithPropagators(propagation.TraceContext{}),
			otelgrpc.WithMeterProvider(noop.NewMeterProvider()),
		)))
	if err != nil {
		return nil, fmt.Errorf("create push gRPC client: %w", err)
	}
	return &Client{conn: conn, service: pushv1.NewPushServiceClient(conn), timeout: timeout, duration: duration}, nil
}

func (c *Client) RequestPosition(ctx context.Context, tripID, driverID uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	started := time.Now()
	_, err := c.service.SendPush(ctx, &pushv1.SendPushRequest{
		RequestId: uuid.NewString(), RecipientId: driverID.String(), Kind: pushv1.PushKind_PUSH_KIND_REQUEST_POSITION,
		Data: map[string]string{"trip_id": tripID.String()},
	})
	code := status.Code(err)
	c.duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(
		attribute.String("rpc.method", pushv1.PushService_SendPush_FullMethodName),
		attribute.Int("rpc.grpc.status_code", int(code)),
	))
	if err != nil {
		return fmt.Errorf("send push (%s): %w", code, err)
	}
	return nil
}

func (c *Client) Close() error { return c.conn.Close() }
