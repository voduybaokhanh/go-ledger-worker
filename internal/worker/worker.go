// Package worker xử lý outbox: claim theo lô, gọi Handler, rồi chốt DONE / hẹn retry /
// DEAD. Giao hàng là at-least-once nên Handler phải idempotent.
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

// Handler thực hiện tác dụng phụ cho một event. Trả lỗi = thất bại, worker sẽ retry
// với backoff. Nó có thể bị gọi lại cho cùng event (xem ClaimBatch), nên phải idempotent.
type Handler interface {
	Handle(ctx context.Context, ev Event) error
}

// Queue khai báo phía consumer đúng những gì worker cần; *store.OutboxRepo thoả sẵn.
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
	forceStopGrace         = 5 * time.Second  // chờ thêm sau khi ép huỷ job quá hạn shutdown
	dbCallTimeout          = 10 * time.Second // trần cho claim/mark, chạy cả khi ctx đã huỷ
	maxLastErrorLen        = 1000
)

type Config struct {
	Concurrency  int           // số job chạy đồng thời tối đa
	MaxAttempts  int           // lần thử tối đa; hết thì DEAD
	PollInterval time.Duration // nghỉ giữa các lần claim khi không có job
	Lease        time.Duration // thời gian giữ dòng trước khi coi worker đã chết

	BackoffBase     time.Duration // mặc định 1s
	BackoffMax      time.Duration // mặc định 5m
	ShutdownTimeout time.Duration // chờ job đang chạy khi dừng; mặc định 30s

	Now  func() time.Time // nil = time.Now; inject để test điều khiển lịch retry/lease
	Rand func() float64   // nil = math/rand/v2; nguồn jitter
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

// Run claim và xử lý đến khi ctx bị huỷ. Khi dừng: không claim thêm, đợi job đang chạy
// tối đa ShutdownTimeout, quá hạn thì huỷ ctx của handler. Job không kịp chốt vẫn an
// toàn vì lease hết hạn sẽ được claim lại. Lỗi DB tạm thời chỉ log rồi thử lại.
func (w *Worker) Run(ctx context.Context) error {
	// Handler dùng ctx riêng: huỷ ctx của Run không được giết job đang chạy giữa chừng.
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
			slots <- struct{}{} // chỉ vòng lặp này thêm vào nên không bao giờ chặn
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

// claim chạy không phụ thuộc ctx của Run: huỷ giữa chừng có thể để dòng PROCESSING
// mà không ai giữ, chỉ được cứu lại sau khi lease hết hạn.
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
	// Dòng đã hết lease quá nhiều lần: nhiều khả năng chính nó làm chết worker (poison),
	// chốt DEAD thay vì chạy lại vô hạn.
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

// finish ghi trạng thái (không phụ thuộc ctx đã huỷ, có trần thời gian) và log kết quả.
// Ghi lỗi không retry tại chỗ: dòng còn PROCESSING sẽ được claim lại khi lease hết hạn.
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

// sanitizeError cắt gọn và loại byte Postgres không nhận (NUL, UTF-8 hỏng do cắt giữa rune).
func sanitizeError(err error) string {
	s := err.Error()
	if len(s) > maxLastErrorLen {
		s = s[:maxLastErrorLen]
	}
	return strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "")
}

func isLeaseLost(err error) bool { return errors.Is(err, store.ErrLeaseLost) }
