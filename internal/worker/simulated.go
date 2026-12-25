package worker

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"
)

// ErrSimulatedFailure is the error SimulatedHandler returns when the simulated "external system" fails.
var ErrSimulatedFailure = errors.New("simulated external system failure")

// SimulatedHandler simulates an external system (no real I/O) for end-to-end runs,
// tests and benchmarks. The zero value always succeeds immediately.
type SimulatedHandler struct {
	FailRate float64        // failure probability per call, 0..1
	Delay    time.Duration  // simulated latency, honors ctx; 0 = no wait
	Rand     func() float64 // nil = math/rand/v2; inject for deterministic tests
}

func (h SimulatedHandler) Handle(ctx context.Context, _ Event) error {
	if h.Delay > 0 {
		t := time.NewTimer(h.Delay)
		defer t.Stop()
		select {
		case <-t.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	rnd := h.Rand
	if rnd == nil {
		rnd = rand.Float64
	}
	if rnd() < h.FailRate {
		return ErrSimulatedFailure
	}
	return nil
}
