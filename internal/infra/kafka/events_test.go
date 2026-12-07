package kafka_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/metric/noop"
	"go.uber.org/mock/gomock"

	"github.com/olgapark/avito-labs/internal/infra/kafka"
	"github.com/olgapark/avito-labs/internal/model"
)

func TestEvents_TripCompleted(t *testing.T) {
	producer := NewMockpublisher(gomock.NewController(t))
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	events, err := kafka.NewEvents(producer, "trip.events.v1", logger, noop.NewMeterProvider().Meter("test"))
	require.NoError(t, err)
	startedAt := time.Date(2026, time.November, 19, 9, 0, 0, 0, time.UTC)
	completed := model.Trip{
		ID: uuid.MustParse("00000000-0000-4000-8000-000000000001"),
		Data: model.CreateTrip{
			UserID:   uuid.MustParse("00000000-0000-4000-8000-000000000002"),
			DriverID: uuid.MustParse("00000000-0000-4000-8000-000000000003"),
			Price:    1450,
		},
		StartedAt: startedAt, FinishedAt: new(startedAt.Add(time.Minute)),
	}
	producer.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, record *kgo.Record) error {
		assert.Equal(t, "trip.events.v1", record.Topic)
		assert.Equal(t, completed.ID.String(), string(record.Key))
		headers := make(map[string]string)
		for _, header := range record.Headers {
			headers[header.Key] = string(header.Value)
		}
		assert.Equal(t, "trip.completed", headers["event_type"])
		assert.Equal(t, "application/json", headers["content-type"])
		id, err := uuid.Parse(headers["event_id"])
		require.NoError(t, err)
		assert.NotEqual(t, uuid.Nil, id)

		var body map[string]any
		require.NoError(t, json.Unmarshal(record.Value, &body))
		assert.Equal(t, headers["event_id"], body["event_id"])
		assert.Equal(t, "trip.completed", body["event_type"])
		assert.Equal(t, completed.ID.String(), body["trip_id"])
		assert.Equal(t, completed.UserID.String(), body["user_id"])
		assert.Equal(t, completed.DriverID.String(), body["driver_id"])
		assert.Equal(t, float64(completed.Price), body["price"])
		assert.Equal(t, startedAt.Format(time.RFC3339), body["started_at"])
		assert.Equal(t, completed.FinishedAt.Format(time.RFC3339), body["finished_at"])
		assert.Regexp(t, "Z$", body["occurred_at"])
		return nil
	})

	events.TripCompleted(t.Context(), completed)
}
