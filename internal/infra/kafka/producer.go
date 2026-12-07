package kafka

import (
	"context"
	"fmt"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

type Producer struct {
	client   *kgo.Client
	timeout  time.Duration
	tracer   trace.Tracer
	duration metric.Float64Histogram
}

func NewProducer(client *kgo.Client, timeout time.Duration, tracer trace.Tracer, meter metric.Meter) (*Producer, error) {
	duration, err := meter.Float64Histogram("messaging.publish.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("create Kafka publish histogram: %w", err)
	}
	return &Producer{client: client, timeout: timeout, tracer: tracer, duration: duration}, nil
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
	err := p.client.ProduceSync(ctx, record).FirstErr()
	p.duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(destination))
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "publish failed")
		return fmt.Errorf("publish to %s: %w", record.Topic, err)
	}
	return nil
}
