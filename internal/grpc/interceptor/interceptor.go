package interceptor

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Interceptors struct {
	logger   *slog.Logger
	duration metric.Float64Histogram
}

func New(logger *slog.Logger, meter metric.Meter) (*Interceptors, error) {
	duration, err := meter.Float64Histogram("rpc.server.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("create gRPC server histogram: %w", err)
	}
	return &Interceptors{logger: logger, duration: duration}, nil
}

func (i *Interceptors) Recover(ctx context.Context, request any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (_ any, err error) {
	defer func() {
		if failure := recover(); failure != nil {
			i.logger.ErrorContext(ctx, "panic in gRPC handler", "panic", failure, "stack", string(debug.Stack()))
			err = status.Error(codes.Internal, "internal server error")
		}
	}()
	return next(ctx, request)
}

func (i *Interceptors) Logging(ctx context.Context, request any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	started := time.Now()
	response, err := next(ctx, request)
	args := []any{"method", info.FullMethod, "grpc_code", status.Code(err).String(), "duration_ms", time.Since(started).Milliseconds()}
	if cause := errors.Unwrap(err); cause != nil {
		i.logger.ErrorContext(ctx, "gRPC request failed", append(args, "error", cause)...)
	} else {
		i.logger.InfoContext(ctx, "gRPC request handled", args...)
	}
	return response, err
}

func (i *Interceptors) Metrics(ctx context.Context, request any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	started := time.Now()
	response, err := next(ctx, request)
	i.duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(
		attribute.String("rpc.method", info.FullMethod),
		attribute.Int("rpc.grpc.status_code", int(status.Code(err))),
	))
	return response, err
}
