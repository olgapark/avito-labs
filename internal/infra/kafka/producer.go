package kafka

//go:generate go tool mockgen -source producer.go -destination producer_mocks_test.go -package kafka

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"syscall"
	"time"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/olgapark/avito-labs/internal/infra/retry"
)

type producerClient interface {
	Produce(ctx context.Context, record *kgo.Record, promise func(*kgo.Record, error))
}

type Producer struct {
	client   producerClient
	timeout  time.Duration
	retry    *retry.Retrier
	tracer   trace.Tracer
	duration metric.Float64Histogram
}

func NewProducer(client producerClient, timeout time.Duration, retrier *retry.Retrier, tracer trace.Tracer, meter metric.Meter) (*Producer, error) {
	duration, err := meter.Float64Histogram("messaging.publish.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("create Kafka publish histogram: %w", err)
	}
	return &Producer{client: client, timeout: timeout, retry: retrier, tracer: tracer, duration: duration}, nil
}

func (p *Producer) Publish(ctx context.Context, record *kgo.Record) error {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	destination := attribute.String("messaging.destination.name", record.Topic)
	ctx, span := p.tracer.Start(ctx, "publish", trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(destination, attribute.String("messaging.system", "kafka")))
	defer span.End()

	headers := recordHeaders{record: record}
	if headers.Get("traceparent") == "" {
		propagation.TraceContext{}.Inject(ctx, headers)
	}
	started := time.Now()
	err := p.retry.Do(ctx, func(ctx context.Context) error {
		attempt := *record
		done := make(chan error, 1)
		p.client.Produce(ctx, &attempt, func(_ *kgo.Record, err error) { done <- err })
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}, retryPublish)
	p.duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(destination))
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "publish failed")
		return fmt.Errorf("publish to %s: %w", record.Topic, err)
	}
	return nil
}

func retryPublish(err error) (bool, *time.Duration) {
	if networkErr, ok := errors.AsType[net.Error](err); ok && networkErr.Timeout() {
		return true, nil
	}
	return kerr.IsRetriable(err) || errors.Is(err, kgo.ErrRecordTimeout) || errors.Is(err, kgo.ErrRecordRetries) ||
		errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE), nil
}
