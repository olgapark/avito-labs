package container

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	"google.golang.org/grpc"
	grpchealth "google.golang.org/grpc/health"
	healthv1 "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"

	"github.com/olgapark/avito-labs/internal/config"
	"github.com/olgapark/avito-labs/internal/consumer/tripcommands"
	"github.com/olgapark/avito-labs/internal/gateway/push"
	tripv1 "github.com/olgapark/avito-labs/internal/generated/trip/v1"
	"github.com/olgapark/avito-labs/internal/grpc/interceptor"
	tripgrpc "github.com/olgapark/avito-labs/internal/grpc/trip"
	"github.com/olgapark/avito-labs/internal/http/health"
	"github.com/olgapark/avito-labs/internal/http/middleware"
	createhandler "github.com/olgapark/avito-labs/internal/http/trip/create"
	finishhandler "github.com/olgapark/avito-labs/internal/http/trip/finish"
	gethandler "github.com/olgapark/avito-labs/internal/http/trip/get"
	positionhandler "github.com/olgapark/avito-labs/internal/http/trip/positions"
	"github.com/olgapark/avito-labs/internal/infra/cache"
	"github.com/olgapark/avito-labs/internal/infra/kafka"
	"github.com/olgapark/avito-labs/internal/infra/postgres"
	"github.com/olgapark/avito-labs/internal/infra/postgres/transaction"
	"github.com/olgapark/avito-labs/internal/infra/ratelimit"
	"github.com/olgapark/avito-labs/internal/infra/retry"
	"github.com/olgapark/avito-labs/internal/infra/telemetry"
	"github.com/olgapark/avito-labs/internal/repository/trip"
	"github.com/olgapark/avito-labs/internal/usecase/trip/create"
	"github.com/olgapark/avito-labs/internal/usecase/trip/finish"
	"github.com/olgapark/avito-labs/internal/usecase/trip/get"
	positionusecase "github.com/olgapark/avito-labs/internal/usecase/trip/positions"
	"github.com/olgapark/avito-labs/internal/worker/positions"
)

type Container struct {
	Server         *http.Server
	GRPC           *grpc.Server
	grpcHealth     *grpchealth.Server
	Logger         logger
	pool           *pgxpool.Pool
	telemetry      *telemetry.Providers
	positions      *positions.Pool
	push           *push.Client
	broker         *kgo.Client
	lag            metric.Registration
	stopBackground context.CancelFunc
	backgroundDone chan struct{}
}

func New(ctx context.Context, cfg *config.Config) (_ *Container, resultErr error) {
	var level slog.Level
	if err := level.UnmarshalText([]byte(cfg.LogLevel)); err != nil {
		return nil, fmt.Errorf("parse log level: %w", err)
	}
	logger := telemetry.NewLogger(os.Stdout, level, cfg.OTELServiceName)
	providers, err := telemetry.New(ctx, cfg, "lab5")
	if err != nil {
		return nil, err
	}
	defer func() {
		if resultErr != nil {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.ShutdownTimeout)
			defer cancel()
			resultErr = errors.Join(resultErr, providers.Shutdown(cleanupCtx))
		}
	}()
	poolConfig, err := postgres.PoolConfig(cfg)
	if err != nil {
		return nil, err
	}
	poolConfig.ConnConfig.Tracer, err = postgres.NewTracer(providers.Traces, providers.Meters)
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return nil, fmt.Errorf("create postgres pool: %w", err)
	}
	defer func() {
		if resultErr != nil {
			pool.Close()
		}
	}()
	pingCtx, cancel := context.WithTimeout(ctx, cfg.DatabaseConnectTimeout)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	repo := trip.New(pool, cfg.DatabaseQueryTimeout)
	tx := transaction.New(pool, cfg.DatabaseQueryTimeout)
	meter := providers.Meters.Meter("trip-service")
	metrics, err := telemetry.NewTripMetrics(meter, repo)
	if err != nil {
		return nil, err
	}
	positionMetrics, err := telemetry.NewPositionMetrics(meter)
	if err != nil {
		return nil, err
	}
	retrier := retry.New(retry.Config{
		MaxAttempts: cfg.PushRetryMaxAttempts, Initial: cfg.PushBackoffInitial, Max: cfg.PushBackoffMax,
		Multiplier: cfg.PushBackoffMultiplier, Jitter: cfg.PushBackoffJitter,
	}, logger)
	limiter := ratelimit.New(cfg.PushRateLimitRPS, cfg.PushRateLimitBurst, time.Now)
	pushClient, err := push.New(cfg.PushGRPCAddr, cfg.PushRequestTimeout, cfg.PushAttemptTimeout, retrier, limiter, providers.Traces, meter)
	if err != nil {
		return nil, err
	}
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, pushClient.Close())
		}
	}()
	var brokerOptions []kgo.Opt
	if cfg.BrokerDialFrom != "" {
		brokerOptions = append(brokerOptions, kafka.DialOverride(cfg.BrokerDialFrom, cfg.BrokerDialTo))
	}
	producerOptions := []kgo.Opt{
		kgo.SeedBrokers(cfg.BrokerBrokers...),
		kgo.AllowIdempotentProduceCancellation(),
		kgo.RecordRetries(0),
		kgo.RecordDeliveryTimeout(cfg.BrokerRequestTimeout),
		kgo.ProduceRequestTimeout(cfg.BrokerRequestTimeout),
	}
	broker, err := kgo.NewClient(append(producerOptions, brokerOptions...)...)
	if err != nil {
		return nil, fmt.Errorf("create Kafka producer: %w", err)
	}
	defer func() {
		if resultErr != nil {
			broker.Close()
		}
	}()
	kafkaTracer := providers.Traces.Tracer("trip-service/kafka")
	producer, err := kafka.NewProducer(broker, cfg.BrokerRequestTimeout, retrier, kafkaTracer, meter)
	if err != nil {
		return nil, err
	}
	events, err := kafka.NewEvents(producer, cfg.TripEventsTopic, logger, meter)
	if err != nil {
		return nil, err
	}
	positionPool := positions.New(positions.Config{
		StaleAfter: cfg.PositionStaleAfter, PushTimeout: cfg.PushRequestTimeout,
		Workers: cfg.PositionWorkers, QueueSize: cfg.PositionQueueSize,
	}, repo, pushClient, positionMetrics, logger, providers.Traces.Tracer("trip-service/positions"))
	if err := telemetry.ObservePositionPool(meter, positionPool); err != nil {
		return nil, err
	}
	tripCache, err := cache.New(cache.Config{TTL: cfg.CacheTTL, MaxEntries: cfg.CacheMaxEntries, Shards: cfg.CacheShards}, repo, time.Now, meter)
	if err != nil {
		return nil, err
	}
	createTrip := create.New(repo, tx, logger, metrics, time.Now, uuid.New, tripCache.Invalidate)
	getTrip := get.New(tripCache)
	finishTrip := finish.PublishOnFinish(finish.New(repo, tx, logger, metrics, time.Now, tripCache.Invalidate), events)
	positionsUC := positionusecase.New(repo, tx, positionPool, positionMetrics, time.Now, tripCache.Invalidate)
	tripPositions := positionhandler.New(positionsUC)
	healthHandler := health.New(pool, cfg.DatabaseQueryTimeout)
	router := chi.NewRouter()
	router.Post("/api/v1/trips", createhandler.New(createTrip).ServeHTTP)
	router.Get("/api/v1/trips/{tripId}", gethandler.New(getTrip).ServeHTTP)
	router.Post("/api/v1/trips/{tripId}/finish", finishhandler.New(finishTrip).ServeHTTP)
	router.Post("/api/v1/trips/{tripId}/positions", tripPositions.Save)
	router.Get("/api/v1/trips/{tripId}/positions", tripPositions.List)
	router.Get("/health", healthHandler.Health)
	router.Get("/ready", healthHandler.Ready)
	handler, err := middleware.Metrics(meter, router)
	if err != nil {
		return nil, err
	}
	handler = middleware.Logging(logger, handler)
	handler = middleware.Tracing(router, providers.Traces, handler)
	handler = middleware.Recover(logger, handler)
	server := &http.Server{
		Addr: cfg.HTTPAddr, Handler: handler,
		ReadTimeout: cfg.HTTPReadTimeout, ReadHeaderTimeout: cfg.HTTPReadHeaderTimeout,
		WriteTimeout: cfg.HTTPWriteTimeout, IdleTimeout: cfg.HTTPIdleTimeout,
	}
	grpcMiddleware, err := interceptor.New(logger, meter)
	if err != nil {
		return nil, err
	}
	grpcServer := grpc.NewServer(
		grpc.ChainUnaryInterceptor(grpcMiddleware.Metrics, grpcMiddleware.Logging, grpcMiddleware.Recover),
		grpc.StatsHandler(otelgrpc.NewServerHandler(
			otelgrpc.WithTracerProvider(providers.Traces), otelgrpc.WithPropagators(propagation.TraceContext{}),
			otelgrpc.WithMeterProvider(noop.NewMeterProvider()),
		)),
	)
	tripv1.RegisterTripServiceServer(grpcServer, tripgrpc.New(createTrip, getTrip, finishTrip, positionsUC))
	grpcHealth := grpchealth.NewServer()
	grpcHealth.SetServingStatus(tripv1.TripService_ServiceDesc.ServiceName, healthv1.HealthCheckResponse_SERVING)
	healthv1.RegisterHealthServer(grpcServer, grpcHealth)
	reflection.Register(grpcServer)

	handlerCommands, err := tripcommands.New(create.NewCommand(createTrip, repo), producer, cfg.TripCommandsDLQTopic, logger, meter)
	if err != nil {
		return nil, err
	}
	lag, err := kafka.ObserveLag(meter, broker, cfg.ConsumerGroup, cfg.TripCommandsTopic, cfg.BrokerRequestTimeout)
	if err != nil {
		return nil, err
	}
	consumer, err := kafka.NewConsumer(cfg.BrokerBrokers, cfg.ConsumerGroup, cfg.TripCommandsTopic,
		cfg.BrokerRequestTimeout, cfg.ConsumerWorkers, handlerCommands, logger, kafkaTracer, brokerOptions...)
	if err != nil {
		return nil, errors.Join(err, lag.Unregister())
	}
	backgroundCtx, stopBackground := context.WithCancel(context.WithoutCancel(ctx))
	backgroundDone := make(chan struct{})
	go func() {
		defer close(backgroundDone)
		var workers sync.WaitGroup
		workers.Go(func() { consumer.Run(backgroundCtx) })
		tripCache.Run(backgroundCtx)
		workers.Wait()
	}()

	positionPool.Start(context.WithoutCancel(ctx), positions.NewTicker(cfg.PositionCheckInterval))
	return &Container{
		Server: server, GRPC: grpcServer, grpcHealth: grpcHealth, Logger: logger,
		pool: pool, telemetry: providers, positions: positionPool, push: pushClient,
		broker: broker, lag: lag, stopBackground: stopBackground, backgroundDone: backgroundDone,
	}, nil
}

func (c *Container) Shutdown(ctx context.Context) error {
	c.grpcHealth.Shutdown()
	grpcDone := make(chan struct{})
	go func() {
		c.GRPC.GracefulStop()
		close(grpcDone)
	}()

	serverErr := c.Server.Shutdown(ctx)
	if serverErr != nil {
		serverErr = errors.Join(serverErr, c.Server.Close())
	}
	select {
	case <-grpcDone:
	case <-ctx.Done():
		c.GRPC.Stop()
		serverErr = errors.Join(serverErr, ctx.Err())
	}

	c.stopBackground()
	workerErr := c.positions.Shutdown(ctx)
	select {
	case <-c.backgroundDone:
	case <-ctx.Done():
	}
	if err := errors.Join(workerErr, ctx.Err()); err != nil {
		return errors.Join(serverErr, err)
	}
	clientErr := errors.Join(c.push.Close(), c.lag.Unregister())
	c.broker.Close()
	if err := c.telemetry.Shutdown(ctx); err != nil {
		c.Logger.WarnContext(ctx, "telemetry shutdown failed", "error", err)
	}
	c.pool.Close()
	return errors.Join(serverErr, clientErr)
}
