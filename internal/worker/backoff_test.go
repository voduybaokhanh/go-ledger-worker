package worker

import (
	"testing"
	"time"
)

func TestBackoff(t *testing.T) {
	const base, max = time.Second, 10 * time.Second
	cases := []struct {
		name    string
		attempt int
		rnd     float64
		want    time.Duration
	}{
		{"attempt 1, rnd 0 = lower half", 1, 0, 500 * time.Millisecond},
		{"attempt 1, rnd 0.5", 1, 0.5, 750 * time.Millisecond},
		{"attempt 2 doubles", 2, 0, time.Second},
		{"attempt 3", 3, 0, 2 * time.Second},
		{"attempt 4 = 8s", 4, 0, 4 * time.Second},
		{"attempt 5 hits the 10s cap", 5, 0, 5 * time.Second},
		{"attempt 6 still capped", 6, 0.5, 7500 * time.Millisecond},
		{"attempt 0 treated as 1", 0, 0, 500 * time.Millisecond},
		{"negative attempt treated as 1", -3, 0, 500 * time.Millisecond},
		{"very large attempt does not overflow", 1000, 0, 5 * time.Second},
		{"rnd >= 1 is clamped to just under 1", 1, 5, 999999999 * time.Nanosecond},
		{"rnd < 0 is clamped to 0", 1, -1, 500 * time.Millisecond},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Backoff(tc.attempt, base, max, func() float64 { return tc.rnd })
			if got != tc.want {
				t.Fatalf("Backoff(%d) = %v, want %v", tc.attempt, got, tc.want)
			}
		})
	}
}

func TestBackoffNeverExceedsCapAndStaysPositive(t *testing.T) {
	for attempt := 1; attempt <= 200; attempt++ {
		for _, r := range []float64{0, 0.3, 0.9999} {
			d := Backoff(attempt, 100*time.Millisecond, time.Minute, func() float64 { return r })
			if d <= 0 || d > time.Minute {
				t.Fatalf("attempt=%d rnd=%v d=%v outside (0, 1m]", attempt, r, d)
			}
		}
	}
}

func TestBackoffBaseAboveMaxUsesMax(t *testing.T) {
	if got := Backoff(1, time.Hour, time.Minute, func() float64 { return 0 }); got != 30*time.Second {
		t.Fatalf("got %v want 30s", got)
	}
}
