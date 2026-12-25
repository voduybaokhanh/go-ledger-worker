package config

import (
	"strings"
	"testing"
	"time"
)

func TestLoadRequiresDatabaseURL(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	if _, err := Load(); err == nil {
		t.Fatal("want error when DATABASE_URL is empty")
	}
}

func TestLoadDefaultsHTTPAddr(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("HTTP_ADDR", "")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPAddr != ":8080" {
		t.Fatalf("HTTPAddr = %q, want :8080", c.HTTPAddr)
	}
}

func setBase(t *testing.T) {
	t.Helper()
	t.Setenv("DATABASE_URL", "postgres://x")
	for _, k := range []string{"WORKER_CONCURRENCY", "WORKER_MAX_ATTEMPTS", "WORKER_POLL_INTERVAL", "WORKER_LEASE"} {
		t.Setenv(k, "")
	}
}

func TestLoadWorkerDefaults(t *testing.T) {
	setBase(t)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.WorkerConcurrency != 4 || c.WorkerMaxAttempts != 5 ||
		c.WorkerPollInterval != 200*time.Millisecond || c.WorkerLease != 30*time.Second {
		t.Fatalf("defaults sai: %+v", c)
	}
}

func TestLoadWorkerOverrides(t *testing.T) {
	setBase(t)
	t.Setenv("WORKER_CONCURRENCY", "16")
	t.Setenv("WORKER_MAX_ATTEMPTS", "3")
	t.Setenv("WORKER_POLL_INTERVAL", "50ms")
	t.Setenv("WORKER_LEASE", "2m")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.WorkerConcurrency != 16 || c.WorkerMaxAttempts != 3 ||
		c.WorkerPollInterval != 50*time.Millisecond || c.WorkerLease != 2*time.Minute {
		t.Fatalf("override sai: %+v", c)
	}
}

func TestLoadWorkerRejectsBadValues(t *testing.T) {
	cases := []struct{ env, val string }{
		{"WORKER_CONCURRENCY", "0"},
		{"WORKER_CONCURRENCY", "-1"},
		{"WORKER_CONCURRENCY", "abc"},
		{"WORKER_CONCURRENCY", "100000"},
		{"WORKER_MAX_ATTEMPTS", "0"},
		{"WORKER_MAX_ATTEMPTS", "x"},
		{"WORKER_POLL_INTERVAL", "0s"},
		{"WORKER_POLL_INTERVAL", "-5s"},
		{"WORKER_POLL_INTERVAL", "200"}, // missing unit
		{"WORKER_LEASE", "0"},
		{"WORKER_LEASE", "soon"},
	}
	for _, tc := range cases {
		t.Run(tc.env+"="+tc.val, func(t *testing.T) {
			setBase(t)
			t.Setenv(tc.env, tc.val)
			_, err := Load()
			if err == nil {
				t.Fatal("want error")
			}
			if !strings.Contains(err.Error(), tc.env) {
				t.Fatalf("error must name the variable %s: %v", tc.env, err)
			}
		})
	}
}
