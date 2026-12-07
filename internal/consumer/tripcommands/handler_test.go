package tripcommands_test

import (
	"context"
	"fmt"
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

	"github.com/olgapark/avito-labs/internal/consumer/tripcommands"
	"github.com/olgapark/avito-labs/internal/model"
)

func TestHandler_Handle(t *testing.T) {
	const dlqTopic = "trip.commands.v1.dlq"
	command := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	user := uuid.MustParse("00000000-0000-4000-8000-000000000002")
	driver := uuid.MustParse("00000000-0000-4000-8000-000000000003")
	valid := commandJSON(command, user, driver)
	input := model.CreateTrip{UserID: user, DriverID: driver, Price: 1450, EndLatitude: 5, EndLongitude: 6}
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	meter := noop.NewMeterProvider().Meter("test")

	tests := []struct {
		name       string
		body       []byte
		setup      func(*MockcreateCommand)
		wantReason string
	}{
		{
			name: "валидная команда создаёт поездку",
			body: valid,
			setup: func(create *MockcreateCommand) {
				create.EXPECT().Execute(gomock.Any(), command, input).Return(false, nil)
			},
		},
		{
			name: "повторная команда подтверждается",
			body: valid,
			setup: func(create *MockcreateCommand) {
				create.EXPECT().Execute(gomock.Any(), command, input).Return(true, nil)
			},
		},
		{name: "битое сообщение уходит в DLQ", body: []byte("{"), wantReason: "invalid_message"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			create, dlq := NewMockcreateCommand(ctrl), NewMockpublisher(ctrl)
			handler, err := tripcommands.New(create, dlq, dlqTopic, logger, meter)
			require.NoError(t, err)
			record := &kgo.Record{
				Topic: "trip.commands.v1", Key: []byte(driver.String()), Value: tt.body, Partition: 2, Offset: 9,
				Headers: []kgo.RecordHeader{{Key: "content-type", Value: []byte("application/json")}},
			}
			if tt.setup != nil {
				tt.setup(create)
			}
			if tt.wantReason != "" {
				dlq.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, sent *kgo.Record) error {
					assert.Equal(t, dlqTopic, sent.Topic)
					assert.Equal(t, record.Key, sent.Key)
					assert.Equal(t, record.Value, sent.Value)
					headers := make(map[string]string)
					for _, header := range sent.Headers {
						headers[header.Key] = string(header.Value)
					}
					assert.Equal(t, "application/json", headers["content-type"])
					assert.Equal(t, tt.wantReason, headers["dlq.reason"])
					assert.NotEmpty(t, headers["dlq.error"])
					assert.Equal(t, record.Topic, headers["dlq.original_topic"])
					assert.Equal(t, "2", headers["dlq.original_partition"])
					assert.Equal(t, "9", headers["dlq.original_offset"])
					_, err := time.Parse(time.RFC3339Nano, headers["dlq.occurred_at"])
					assert.NoError(t, err)
					return nil
				})
			}

			err = handler.Handle(t.Context(), record)

			assert.NoError(t, err)
		})
	}
}

func commandJSON(command, user, driver uuid.UUID) []byte {
	return []byte(fmt.Sprintf(`{"command_id":%q,"user_id":%q,"driver_id":%q,"price":1450,
		"start_point":{"latitude":0,"longitude":0},"end_point":{"latitude":5,"longitude":6},
		"issued_at":"2026-08-24T12:00:00Z","future_field":true}`, command, user, driver))
}
