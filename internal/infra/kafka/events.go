package kafka

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/olgapark/avito-labs/internal/model"
)

//go:generate go tool mockgen -source events.go -destination events_mocks_test.go -package kafka_test

type publisher interface {
	Publish(context.Context, *kgo.Record) error
}

const tripCompleted = "trip.completed"

type completedEvent struct {
	EventID    uuid.UUID `json:"event_id"`
	EventType  string    `json:"event_type"`
	TripID     uuid.UUID `json:"trip_id"`
	UserID     uuid.UUID `json:"user_id"`
	DriverID   uuid.UUID `json:"driver_id"`
	Price      int64     `json:"price"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	OccurredAt time.Time `json:"occurred_at"`
}

type Events struct {
	producer  publisher
	topic     string
	logger    *slog.Logger
	published metric.Int64Counter
}

func NewEvents(producer publisher, topic string, logger *slog.Logger, meter metric.Meter) (*Events, error) {
	published, err := meter.Int64Counter("tripgo.events.published", metric.WithUnit("{event}"))
	if err != nil {
		return nil, fmt.Errorf("create published events counter: %w", err)
	}
	return &Events{producer: producer, topic: topic, logger: logger, published: published}, nil
}

func (e *Events) TripCompleted(ctx context.Context, trip model.Trip) {
	event := completedEvent{
		EventID: uuid.New(), EventType: tripCompleted, TripID: trip.ID, UserID: trip.UserID,
		DriverID: trip.DriverID, Price: trip.Price, StartedAt: trip.StartedAt.UTC(),
		FinishedAt: trip.FinishedAt.UTC(), OccurredAt: time.Now().UTC(),
	}
	body, err := json.Marshal(event)
	if err == nil {
		err = e.producer.Publish(context.WithoutCancel(ctx), &kgo.Record{
			Topic: e.topic, Key: []byte(trip.ID.String()), Value: body,
			Headers: []kgo.RecordHeader{
				{Key: "event_type", Value: []byte(event.EventType)},
				{Key: "event_id", Value: []byte(event.EventID.String())},
				{Key: "content-type", Value: []byte("application/json")},
			},
		})
	}
	result := "ok"
	if err != nil {
		result = "error"
		e.logger.ErrorContext(ctx, "trip completion event failed", "trip_id", trip.ID, "event_id", event.EventID, "error", err)
	}
	e.published.Add(ctx, 1, metric.WithAttributes(attribute.String("event_type", tripCompleted), attribute.String("result", result)))
}
