package kafka

import (
	"context"
	"fmt"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/metric"
)

func ObserveLag(meter metric.Meter, client *kgo.Client, group, topic string, timeout time.Duration) (metric.Registration, error) {
	lag, err := meter.Int64ObservableGauge("tripgo.consumer.lag", metric.WithUnit("{message}"))
	if err != nil {
		return nil, fmt.Errorf("create consumer lag gauge: %w", err)
	}
	admin := kadm.NewClient(client)
	registration, err := meter.RegisterCallback(func(ctx context.Context, observer metric.Observer) error {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		groups, err := admin.Lag(ctx, group)
		if err != nil {
			return fmt.Errorf("fetch Kafka consumer lag: %w", err)
		}
		result := groups[group]
		if err := result.Error(); err != nil {
			return fmt.Errorf("read Kafka consumer lag: %w", err)
		}
		partitions := result.Lag[topic]
		if len(partitions) == 0 {
			return nil
		}
		var total int64
		for partition, entry := range partitions {
			if entry.Err != nil {
				return fmt.Errorf("read Kafka consumer lag for partition %d: %w", partition, entry.Err)
			}
			total += entry.Lag
		}
		observer.ObserveInt64(lag, total)
		return nil
	}, lag)
	if err != nil {
		return nil, fmt.Errorf("register consumer lag gauge: %w", err)
	}
	return registration, nil
}
