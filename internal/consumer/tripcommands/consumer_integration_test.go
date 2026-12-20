//go:build integration

package tripcommands_test

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/olgapark/avito-labs/internal/consumer/tripcommands"
	"github.com/olgapark/avito-labs/internal/infra/kafka"
	"github.com/olgapark/avito-labs/internal/infra/postgres/transaction"
	"github.com/olgapark/avito-labs/internal/infra/retry"
	"github.com/olgapark/avito-labs/internal/infra/telemetry"
	triprepo "github.com/olgapark/avito-labs/internal/repository/trip"
	"github.com/olgapark/avito-labs/internal/usecase/trip/create"
)

const requestTimeout = 3 * time.Second

func TestConsumer_CreatesTripsAndContinuesAfterDLQ(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	databaseURL, brokerAddresses := os.Getenv("DATABASE_URL"), os.Getenv("BROKER_BROKERS")
	require.NotEmpty(t, databaseURL, "укажите DATABASE_URL")
	require.NotEmpty(t, brokerAddresses, "укажите BROKER_BROKERS")
	brokers := strings.Split(brokerAddresses, ",")

	pool, err := pgxpool.New(ctx, databaseURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	broker, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.RecordDeliveryTimeout(requestTimeout))
	require.NoError(t, err)
	t.Cleanup(broker.Close)
	admin := kadm.NewClient(broker)

	topic := "trip.commands.test." + uuid.NewString()
	dlq := topic + ".dlq"
	group := topic + ".consumer"
	topics, err := admin.CreateTopics(ctx, 1, 1, nil, topic, dlq)
	require.NoError(t, err)
	require.NoError(t, topics.Error())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), requestTimeout)
		defer cancel()
		deleted, err := admin.DeleteTopics(ctx, topic, dlq)
		assert.NoError(t, err)
		assert.NoError(t, deleted.Error())
	})

	user, driver, nextDriver := uuid.New(), uuid.New(), uuid.New()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), requestTimeout)
		defer cancel()
		_, err := pool.Exec(ctx, "DELETE FROM trips WHERE user_id = $1", user)
		assert.NoError(t, err)
	})
	startConsumer(t, ctx, pool, broker, brokers, topic, group, dlq)

	command := commandJSON(uuid.New(), user, driver)
	broken := []byte("{")
	records := []*kgo.Record{
		{Topic: topic, Key: []byte(driver.String()), Value: command},
		{Topic: topic, Key: []byte(driver.String()), Value: command},
		{Topic: topic, Key: []byte(driver.String()), Value: broken},
		{Topic: topic, Key: []byte(nextDriver.String()), Value: commandJSON(uuid.New(), user, nextDriver)},
	}
	require.NoError(t, broker.ProduceSync(ctx, records...).FirstErr())

	require.Eventually(t, func() bool {
		offsets, err := admin.FetchOffsets(ctx, group)
		offset, found := offsets.Lookup(topic, 0)
		return err == nil && found && offset.Err == nil && offset.At == int64(len(records))
	}, 15*time.Second, 100*time.Millisecond, "consumer должен подтвердить все четыре сообщения")

	var tripDrivers []string
	err = pool.QueryRow(ctx, "SELECT ARRAY(SELECT driver_id::text FROM trips WHERE user_id = $1)", user).Scan(&tripDrivers)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{driver.String(), nextDriver.String()}, tripDrivers)

	reader, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.ConsumeTopics(dlq))
	require.NoError(t, err)
	defer reader.Close()
	fetches := reader.PollRecords(ctx, 2)
	require.NoError(t, fetches.Err())
	messages := fetches.Records()
	require.Len(t, messages, 1, "в DLQ должно быть только битое сообщение")
	assert.Equal(t, broken, messages[0].Value)
}

func startConsumer(t *testing.T, ctx context.Context, pool *pgxpool.Pool, broker *kgo.Client, brokers []string, topic, group, dlq string) {
	t.Helper()
	logger := slog.Default()
	meter := noop.NewMeterProvider().Meter("integration")
	tracer := tracenoop.NewTracerProvider().Tracer("integration")
	repo := triprepo.New(pool, requestTimeout)
	tx := transaction.New(pool, requestTimeout)
	metrics, err := telemetry.NewTripMetrics(meter, repo)
	require.NoError(t, err)
	createTrip := create.New(repo, tx, logger, metrics, time.Now, uuid.New, func(context.Context, uuid.UUID) {})
	retrier := retry.New(retry.Config{MaxAttempts: 1}, logger)
	producer, err := kafka.NewProducer(broker, requestTimeout, retrier, tracer, meter)
	require.NoError(t, err)
	handler, err := tripcommands.New(create.NewCommand(createTrip, repo), producer, dlq, logger, meter)
	require.NoError(t, err)
	consumer, err := kafka.NewConsumer(brokers, group, topic, requestTimeout, 1, handler, logger, tracer)
	require.NoError(t, err)

	ctx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		consumer.Run(ctx)
	}()
	t.Cleanup(func() {
		stop()
		select {
		case <-done:
		case <-time.After(2 * requestTimeout):
			t.Error("Kafka consumer did not stop")
		}
	})
}
