package kafka

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

const maxPollRecords = 16

type commandHandler interface {
	Handle(context.Context, *kgo.Record) error
}

type Consumer struct {
	client  *kgo.Client
	handler commandHandler
	logger  *slog.Logger
	tracer  trace.Tracer
	timeout time.Duration
	workers int
}

func NewConsumer(brokers []string, group, topic string, timeout time.Duration, workers int, handler commandHandler,
	logger *slog.Logger, tracer trace.Tracer, opts ...kgo.Opt,
) (*Consumer, error) {
	options := []kgo.Opt{
		kgo.SeedBrokers(brokers...),
		kgo.ConsumerGroup(group),
		kgo.ConsumeTopics(topic),
		kgo.DisableAutoCommit(),
		kgo.BlockRebalanceOnPoll(),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
	}
	client, err := kgo.NewClient(append(options, opts...)...)
	if err != nil {
		return nil, fmt.Errorf("create Kafka consumer: %w", err)
	}
	return &Consumer{client: client, handler: handler, logger: logger, tracer: tracer, timeout: timeout, workers: workers}, nil
}

func (c *Consumer) Run(ctx context.Context) {
	defer c.client.CloseAllowingRebalance()
	for ctx.Err() == nil {
		fetches := c.client.PollRecords(ctx, maxPollRecords)
		fetches.EachError(func(topic string, partition int32, err error) {
			if !errors.Is(err, context.Canceled) {
				c.logger.WarnContext(ctx, "Kafka fetch failed", "topic", topic, "partition", partition, "error", err)
			}
		})
		c.processBatch(ctx, fetches)
		c.client.AllowRebalance()
	}
}

type partitionResult struct {
	first, acknowledged, failed *kgo.Record
}

func (c *Consumer) processBatch(ctx context.Context, fetches kgo.Fetches) {
	partitions := make(map[int32][]*kgo.Record)
	fetches.EachRecord(func(record *kgo.Record) {
		partitions[record.Partition] = append(partitions[record.Partition], record)
	})

	results := make([]partitionResult, len(partitions))
	slots := make(chan struct{}, c.workers)
	var workers sync.WaitGroup
	index := 0
	for _, records := range partitions {
		result := &results[index]
		index++
		slots <- struct{}{}
		workers.Go(func() {
			defer func() { <-slots }()
			*result = c.processPartition(ctx, records)
		})
	}
	workers.Wait()

	acknowledged := make([]*kgo.Record, 0, len(results))
	for _, result := range results {
		if result.acknowledged != nil {
			acknowledged = append(acknowledged, result.acknowledged)
		}
	}
	if err := c.commit(ctx, acknowledged); err != nil {
		c.logger.WarnContext(ctx, "Kafka offset commit failed", "error", err)
		for index := range results {
			results[index].failed = results[index].first
		}
	}
	c.rewind(results)
}

func (c *Consumer) processPartition(ctx context.Context, records []*kgo.Record) partitionResult {
	result := partitionResult{first: records[0]}
	for _, record := range records {
		if ctx.Err() != nil {
			break
		}
		if err := c.consume(context.WithoutCancel(ctx), record); err != nil {
			result.failed = record
			break
		}
		result.acknowledged = record
	}
	return result
}

func (c *Consumer) consume(ctx context.Context, record *kgo.Record) error {
	ctx = propagation.TraceContext{}.Extract(ctx, recordHeaders{record: record})
	ctx, span := c.tracer.Start(ctx, "consume", trace.WithSpanKind(trace.SpanKindConsumer), trace.WithAttributes(
		attribute.String("messaging.system", "kafka"),
		attribute.String("messaging.destination.name", record.Topic),
		attribute.Int64("messaging.kafka.offset", record.Offset),
	))
	defer span.End()
	if err := c.handler.Handle(ctx, record); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "command could not be acknowledged")
		c.logger.ErrorContext(ctx, "trip command could not be acknowledged", "topic", record.Topic,
			"partition", record.Partition, "offset", record.Offset, "error", err)
		return err
	}
	return nil
}

func (c *Consumer) commit(ctx context.Context, records []*kgo.Record) error {
	if len(records) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.timeout)
	defer cancel()
	return c.client.CommitRecords(ctx, records...)
}

func (c *Consumer) rewind(results []partitionResult) {
	offsets := make(map[string]map[int32]kgo.EpochOffset)
	for _, result := range results {
		record := result.failed
		if record == nil {
			continue
		}
		if offsets[record.Topic] == nil {
			offsets[record.Topic] = make(map[int32]kgo.EpochOffset)
		}
		offsets[record.Topic][record.Partition] = kgo.EpochOffset{Epoch: record.LeaderEpoch, Offset: record.Offset}
	}
	c.client.SetOffsets(offsets)
}
