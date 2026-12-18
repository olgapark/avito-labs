package tripcommands

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/olgapark/avito-labs/internal/domain/trip"
	"github.com/olgapark/avito-labs/internal/model"
)

//go:generate go tool mockgen -source handler.go -destination mocks_test.go -package tripcommands_test

type createCommand interface {
	Execute(context.Context, uuid.UUID, model.CreateTrip) (bool, error)
}

type publisher interface {
	Publish(context.Context, *kgo.Record) error
}

type Handler struct {
	create   createCommand
	dlq      publisher
	topic    string
	logger   *slog.Logger
	consumed metric.Int64Counter
}

func New(create createCommand, dlq publisher, topic string, logger *slog.Logger, meter metric.Meter) (*Handler, error) {
	consumed, err := meter.Int64Counter("tripgo.commands.consumed", metric.WithUnit("{command}"))
	if err != nil {
		return nil, fmt.Errorf("create consumed commands counter: %w", err)
	}
	return &Handler{create: create, dlq: dlq, topic: topic, logger: logger, consumed: consumed}, nil
}

func (h *Handler) Handle(ctx context.Context, record *kgo.Record) error {
	id, input, err := decode(record.Value)
	result := "ok"
	if err == nil {
		var duplicate bool
		duplicate, err = h.create.Execute(ctx, id, input)
		if duplicate {
			result = "duplicate"
		}
	}
	if err != nil {
		if err := h.sendToDLQ(ctx, record, err); err != nil {
			return err
		}
		result = "dlq"
	}
	h.consumed.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
	return nil
}

func (h *Handler) sendToDLQ(ctx context.Context, original *kgo.Record, cause error) error {
	reason := failureReason(cause)
	record := &kgo.Record{
		Topic: h.topic, Key: original.Key, Value: original.Value, Timestamp: original.Timestamp,
		Headers: append(slices.Clone(original.Headers),
			header("dlq.reason", reason),
			header("dlq.error", cause.Error()),
			header("dlq.original_topic", original.Topic),
			header("dlq.original_partition", strconv.FormatInt(int64(original.Partition), 10)),
			header("dlq.original_offset", strconv.FormatInt(original.Offset, 10)),
			header("dlq.occurred_at", time.Now().UTC().Format(time.RFC3339Nano)),
		),
	}
	if err := h.dlq.Publish(ctx, record); err != nil {
		return fmt.Errorf("send unprocessed trip command to DLQ: %w", err)
	}
	h.logger.ErrorContext(ctx, "trip command sent to DLQ", "topic", original.Topic,
		"partition", original.Partition, "offset", original.Offset, "reason", reason)
	return nil
}

func failureReason(err error) string {
	switch {
	case errors.Is(err, errInvalidCommand):
		return "invalid_message"
	case errors.Is(err, trip.ErrDriverBusy):
		return "driver_busy"
	default:
		if _, ok := errors.AsType[*trip.ValidationError](err); ok {
			return "validation"
		}
		return "processing_error"
	}
}

func header(key, value string) kgo.RecordHeader {
	return kgo.RecordHeader{Key: key, Value: []byte(value)}
}
