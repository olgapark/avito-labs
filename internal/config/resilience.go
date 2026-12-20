package config

import (
	"fmt"
	"math"
	"strconv"
)

func (c *Config) loadResilience() error {
	for _, variable := range []struct {
		name     string
		fallback string
		target   *int
	}{
		{"PUSH_RETRY_MAX_ATTEMPTS", "3", &c.PushRetryMaxAttempts},
		{"PUSH_RATE_LIMIT_BURST", "40", &c.PushRateLimitBurst},
		{"CACHE_MAX_ENTRIES", "10000", &c.CacheMaxEntries},
		{"CACHE_SHARDS", "16", &c.CacheShards},
	} {
		value, err := strconv.Atoi(envDefault(variable.name, variable.fallback))
		if err != nil || value <= 0 {
			return fmt.Errorf("%s must be a positive integer", variable.name)
		}
		*variable.target = value
	}
	for _, variable := range []struct {
		name     string
		fallback string
		target   *float64
	}{
		{"PUSH_BACKOFF_MULTIPLIER", "2.0", &c.PushBackoffMultiplier},
		{"PUSH_BACKOFF_JITTER", "0.2", &c.PushBackoffJitter},
		{"PUSH_RATE_LIMIT_RPS", "20", &c.PushRateLimitRPS},
	} {
		value, err := strconv.ParseFloat(envDefault(variable.name, variable.fallback), 64)
		if err != nil || value <= 0 || math.IsNaN(value) || math.IsInf(value, 0) {
			return fmt.Errorf("%s must be a positive number", variable.name)
		}
		*variable.target = value
	}
	if c.PushBackoffInitial > c.PushBackoffMax {
		return fmt.Errorf("PUSH_BACKOFF_INITIAL must not exceed PUSH_BACKOFF_MAX")
	}
	if c.PushBackoffMultiplier <= 1 || c.PushBackoffJitter > 1 {
		return fmt.Errorf("PUSH_BACKOFF_MULTIPLIER must exceed 1 and PUSH_BACKOFF_JITTER must not exceed 1")
	}
	if c.CacheShards > c.CacheMaxEntries {
		return fmt.Errorf("CACHE_SHARDS must not exceed CACHE_MAX_ENTRIES")
	}
	return nil
}
