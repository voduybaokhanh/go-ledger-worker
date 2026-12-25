package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

const maxWorkerConcurrency = 256

type Config struct {
	HTTPAddr    string
	DatabaseURL string

	WorkerConcurrency  int
	WorkerMaxAttempts  int
	WorkerPollInterval time.Duration
	WorkerLease        time.Duration
}

// Load reads env; DATABASE_URL is required because there is no safe default for a secret.
// Invalid WORKER_* values return an error naming the variable instead of silently falling back to a default.
func Load() (Config, error) {
	c := Config{HTTPAddr: os.Getenv("HTTP_ADDR"), DatabaseURL: os.Getenv("DATABASE_URL")}
	if c.HTTPAddr == "" {
		c.HTTPAddr = ":8080"
	}
	if c.DatabaseURL == "" {
		return Config{}, fmt.Errorf("config: DATABASE_URL is required")
	}

	var err error
	if c.WorkerConcurrency, err = envInt("WORKER_CONCURRENCY", 4, 1, maxWorkerConcurrency); err != nil {
		return Config{}, err
	}
	if c.WorkerMaxAttempts, err = envInt("WORKER_MAX_ATTEMPTS", 5, 1, 100); err != nil {
		return Config{}, err
	}
	if c.WorkerPollInterval, err = envDuration("WORKER_POLL_INTERVAL", 200*time.Millisecond); err != nil {
		return Config{}, err
	}
	if c.WorkerLease, err = envDuration("WORKER_LEASE", 30*time.Second); err != nil {
		return Config{}, err
	}
	return c, nil
}

func envInt(key string, def, min, max int) (int, error) {
	raw := os.Getenv(key)
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < min || n > max {
		return 0, fmt.Errorf("config: %s must be an integer in [%d, %d], got %q", key, min, max, raw)
	}
	return n, nil
}

func envDuration(key string, def time.Duration) (time.Duration, error) {
	raw := os.Getenv(key)
	if raw == "" {
		return def, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("config: %s must be a positive duration like 200ms or 30s, got %q", key, raw)
	}
	return d, nil
}
