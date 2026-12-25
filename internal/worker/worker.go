// Package worker processes the outbox: claim in batches, call the Handler, then finalize DONE / schedule a retry /
// DEAD. Delivery is at-least-once, so the Handler must be idempotent.
package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"github.com/voduybaokhanh/go-ledger-worker/internal/store"
)

type Event = store.OutboxEvent

// Handler performs the side effect for one event. Returning an error = failure, the worker retries
// with backoff. It may be called again for the same event (see ClaimBatch), so it must be idempotent.
type Handler interface {
	Handle(ctx context.Context, ev Event) error
}

// Queue declares on the consumer side exactly what the worker needs; *store.OutboxRepo satisfies it.
type Queue interface {
	ClaimBatch(ctx context.Context, limit int, lease time.Duration, now time.Time) ([]store.OutboxEvent, error)
	MarkDone(ctx context.Context, ev store.OutboxEvent) error
	MarkRetry(ctx context.Context, ev store.OutboxEvent, nextAttemptAt time.Time, lastError string) error
	MarkDead(ctx context.Context, ev store.OutboxEvent, lastError string) error
}

const (
	defaultBackoffBase     = time.Second
	defaultBackoffMax      = 5 * time.Minute
	defaultShutdownTimeout = 30 * time.Second
	forceStopGrace         = 5 * time.Second  // extra wait after force-cancelling jobs past the shutdown deadline
	dbCallTimeout          = 10 * time.Second // cap for claim/mark, applies even when ctx is already cancelled
	maxLastErrorLen        = 1000
)

type Config struct {
	Concurrency  int           // max number of jobs running concurrently
	MaxAttempts  int           // max tries; once exhausted the row is DEAD
	PollInterval time.Duration // pause between claims when there are no jobs
	Lease        time.Duration // how long a row is held before the worker is considered dead

	BackoffBase     time.Duration // default 1s
	BackoffMax      time.Duration // default 5m
	ShutdownTimeout time.Duration // wait for running jobs on stop; default 30s

	Now  func() time.Time // nil = time.Now; inject so tests control the retry/lease schedule
	Rand func() float64   // nil = math/rand/v2; jitter source
}

type Worker struct {
	q   Queue
	h   Handler
	cfg Config
	log *slog.Logger
}

func New(q Queue, h Handler, cfg Config, log *slog.Logger) (*Worker, error) {
	switch {
	case cfg.Concurrency < 1:
		return nil, fmt.Errorf("worker: Concurrency must be >= 1, got %d", cfg.Concurrency)
	case cfg.MaxAttempts < 1:
		return nil, fmt.Errorf("worker: MaxAttempts must be >= 1, got %d", cfg.MaxAttempts)
	case cfg.PollInterval <= 0:
		return nil, fmt.Errorf("worker: PollInterval must be > 0, got %v", cfg.PollInterval)
	case cfg.Lease <= 0:
		return nil, fmt.Errorf("worker: Lease must be > 0, got %v", cfg.Lease)
	}
	if cfg.BackoffBase <= 0 {
		cfg.BackoffBase = defaultBackoffBase
	}
	if cfg.BackoffMax <= 0 {
		cfg.BackoffMax = defaultBackoffMax
	}
	if cfg.ShutdownTimeout <= 0 {
		cfg.ShutdownTimeout = defaultShutdownTimeout
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Rand == nil {
		cfg.Rand = rand.Float64
	}
	return &Worker{q: q, h: h, cfg: cfg, log: log}, nil
}

// Run claims and processes until ctx is cancelled. On stop: no more claims, wait for running jobs
// up to ShutdownTimeout, then cancel the handler's ctx. A job that cannot finalize is still
// safe because the lease expires and the row is claimed again. Transient DB errors are only logged, then retried.
func (w *Worker) Run(ctx context.Context) error {
	// The Handler uses its own ctx: cancelling Run's ctx must not kill a job midway.
	jobCtx, cancelJobs := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelJobs()

	slots := make(chan struct{}, w.cfg.Concurrency)
	wake := make(chan struct{}, 1)
	var wg sync.WaitGroup

	for ctx.Err() == nil {
		free := cap(slots) - len(slots)
		if free == 0 {
			select {
			case <-wake:
			case <-ctx.Done():
			}
			continue
		}
		evs, err := w.claim(ctx, free)
		if err != nil {
			w.log.Error("worker: claim failed", "err", err)
		}
		for _, ev := range evs {
			slots <- struct{}{} // only this loop adds to it, so it never blocks
			wg.Add(1)
			go func() {
				defer wg.Done()
				w.process(jobCtx, ev)
				<-slots
				select {
				case wake <- struct{}{}:
				default:
				}
			}()
		}
		if len(evs) == 0 {
			sleep(ctx, w.cfg.PollInterval)
		}
	}
	return w.drain(&wg, cancelJobs)
}

// claim runs independently of Run's ctx: cancelling midway could leave a PROCESSING row
// that nobody holds, rescued only after the lease expires.
func (w *Worker) claim(ctx context.Context, limit int) ([]store.OutboxEvent, error) {
	if ctx.Err() != nil {
		return nil, nil
	}
	dbCtx, cancel := dbContext(ctx)
	defer cancel()
	return w.q.ClaimBatch(dbCtx, limit, w.cfg.Lease, w.cfg.Now())
}

func (w *Worker) drain(wg *sync.WaitGroup, cancelJobs context.CancelFunc) error {
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()

	select {
	case <-done:
		return nil
	case <-time.After(w.cfg.ShutdownTimeout):
	}
	w.log.Warn("worker: shutdown timeout, cancelling in-flight jobs", "timeout", w.cfg.ShutdownTimeout)
	cancelJobs()
	select {
	case <-done:
		return nil
	case <-time.After(forceStopGrace):
		return fmt.Errorf("worker: jobs still running %v after cancel; rows will be reclaimed when the lease expires", forceStopGrace)
	}
}

func (w *Worker) process(ctx context.Context, ev Event) {
	// A row whose lease expired too many times: most likely it is what kills the worker (poison),
	// finalize it as DEAD instead of rerunning forever.
	if ev.Attempts > w.cfg.MaxAttempts {
		w.finish(ev, func(c context.Context) error {
			return w.q.MarkDead(c, ev, "lease expired too many times without completing")
		})
		return
	}
	err := w.safeHandle(ctx, ev)
	switch {
	case err == nil:
		w.finish(ev, func(c context.Context) error { return w.q.MarkDone(c, ev) })
	case ev.Attempts >= w.cfg.MaxAttempts:
		w.finish(ev, func(c context.Context) error { return w.q.MarkDead(c, ev, sanitizeError(err)) })
	default:
		next := w.cfg.Now().Add(Backoff(ev.Attempts, w.cfg.BackoffBase, w.cfg.BackoffMax, w.cfg.Rand))
		w.finish(ev, func(c context.Context) error { return w.q.MarkRetry(c, ev, next, sanitizeError(err)) })
	}
}

// finish writes the state (independent of a cancelled ctx, with a time cap) and logs the result.
// A write error is not retried in place: the row stays PROCESSING and is claimed again when the lease expires.
func (w *Worker) finish(ev Event, record func(context.Context) error) {
	dbCtx, cancel := dbContext(context.Background())
	defer cancel()
	switch err := record(dbCtx); {
	case err == nil:
	case isLeaseLost(err):
		w.log.Warn("worker: lease lost, dropping result", "outbox_id", ev.ID, "attempt", ev.Attempts)
	default:
		w.log.Error("worker: cannot record result", "outbox_id", ev.ID, "attempt", ev.Attempts, "err", err)
	}
}

func (w *Worker) safeHandle(ctx context.Context, ev Event) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("handler panic: %v", v)
		}
	}()
	return w.h.Handle(ctx, ev)
}

func dbContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), dbCallTimeout)
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	}
}

// sanitizeError truncates and strips bytes Postgres rejects (NUL, UTF-8 broken by cutting mid-rune).
func sanitizeError(err error) string {
	s := err.Error()
	if len(s) > maxLastErrorLen {
		s = s[:maxLastErrorLen]
	}
	return strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "")
}

func isLeaseLost(err error) bool { return errors.Is(err, store.ErrLeaseLost) }
