package worker

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/voduybaokhanh/go-ledger-worker/internal/store"
	"github.com/voduybaokhanh/go-ledger-worker/internal/testdb"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// fakeClock cho test điều khiển lịch retry/lease mà không chờ thật.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock {
	// Phải sau now() của DB, nếu không dòng vừa seed chưa "đến hạn" theo đồng hồ giả.
	return &fakeClock{t: time.Now().Add(time.Hour).Truncate(time.Microsecond)}
}
func (c *fakeClock) Now() time.Time  { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) Set(t time.Time) { c.mu.Lock(); c.t = t; c.mu.Unlock() }

type handlerFunc func(ctx context.Context, ev Event) error

func (f handlerFunc) Handle(ctx context.Context, ev Event) error { return f(ctx, ev) }

type env struct {
	s      *store.Store
	outbox *store.OutboxRepo
}

func newEnv(t *testing.T, rows int) env {
	t.Helper()
	s := testdb.New(t)
	testdb.SeedOutbox(t, s, rows)
	return env{s: s, outbox: store.NewOutboxRepo(s.Pool())}
}

func (e env) cfg(clock *fakeClock) Config {
	c := Config{
		Concurrency: 4, MaxAttempts: 3, PollInterval: 2 * time.Millisecond, Lease: time.Minute,
		BackoffBase: time.Second, BackoffMax: time.Minute,
		Rand: func() float64 { return 0.5 },
	}
	if clock != nil {
		c.Now = clock.Now
	}
	return c
}

// start chạy worker nền; stop huỷ ctx và trả lỗi của Run.
func start(t *testing.T, e env, cfg Config, h Handler) (stop func() error) {
	t.Helper()
	w, err := New(e.outbox, h, cfg, quiet)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	var once sync.Once
	var result error
	stop = func() error {
		once.Do(func() { cancel(); result = <-done })
		return result
	}
	t.Cleanup(func() { _ = stop() })
	return stop
}

type row struct {
	Status   string
	Attempts int
	Next     time.Time
	LastErr  *string
	Order    string
}

func (e env) rows(t *testing.T) []row {
	t.Helper()
	rs, err := e.s.Pool().Query(context.Background(),
		`SELECT o.status, o.attempts, o.next_attempt_at, o.last_error, ord.status
		 FROM outbox o JOIN orders ord ON ord.id = o.order_id ORDER BY o.id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	var out []row
	for rs.Next() {
		var r row
		if err := rs.Scan(&r.Status, &r.Attempts, &r.Next, &r.LastErr, &r.Order); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timeout chờ: %s", what)
}

func (e env) waitFor(t *testing.T, what string, pred func(r row) bool) row {
	t.Helper()
	var last row
	eventually(t, what, func() bool {
		rs := e.rows(t)
		if len(rs) == 0 {
			return false
		}
		last = rs[0]
		return pred(last)
	})
	return last
}

func TestOrderIsProcessedWhenHandlerSucceeds(t *testing.T) {
	e := newEnv(t, 1)
	start(t, e, e.cfg(nil), SimulatedHandler{})

	r := e.waitFor(t, "outbox DONE", func(r row) bool { return r.Status == "DONE" })
	if r.Order != "PROCESSED" || r.Attempts != 1 {
		t.Fatalf("order=%s attempts=%d, want PROCESSED/1", r.Order, r.Attempts)
	}
}

func TestRetriesFollowBackoffScheduleThenSucceed(t *testing.T) {
	e := newEnv(t, 1)
	clock := newFakeClock()
	cfg := e.cfg(clock) // rand cố định 0.5 => Backoff(n) tất định
	var calls atomic.Int32
	h := handlerFunc(func(context.Context, Event) error {
		if calls.Add(1) <= 2 {
			return errors.New("external down")
		}
		return nil
	})
	start(t, e, cfg, h)

	for attempt := 1; attempt <= 2; attempt++ {
		r := e.waitFor(t, "retry được hẹn lịch", func(r row) bool { return r.Status == "PENDING" && r.Attempts == attempt })
		want := clock.Now().Add(Backoff(attempt, cfg.BackoffBase, cfg.BackoffMax, cfg.Rand))
		if !r.Next.Equal(want) {
			t.Fatalf("attempt %d: next_attempt_at=%v want %v", attempt, r.Next, want)
		}
		if r.LastErr == nil || *r.LastErr != "external down" {
			t.Fatalf("last_error=%v", r.LastErr)
		}
		time.Sleep(30 * time.Millisecond) // chưa tới hạn thì handler không được chạy lại
		if got := int(calls.Load()); got != attempt {
			t.Fatalf("handler chạy %d lần trước hạn retry, want %d", got, attempt)
		}
		clock.Set(r.Next)
	}
	r := e.waitFor(t, "DONE sau retry", func(r row) bool { return r.Status == "DONE" })
	if r.Attempts != 3 || r.Order != "PROCESSED" || calls.Load() != 3 {
		t.Fatalf("attempts=%d order=%s calls=%d", r.Attempts, r.Order, calls.Load())
	}
}

func TestPersistentFailureEndsDeadAndOrderFailed(t *testing.T) {
	e := newEnv(t, 1)
	clock := newFakeClock()
	var calls atomic.Int32
	h := handlerFunc(func(context.Context, Event) error {
		calls.Add(1)
		return errors.New("always broken")
	})
	cfg := e.cfg(clock)
	cfg.Lease = 1000 * 24 * time.Hour // đồng hồ nhảy 1h/5ms không được làm lease hết hạn
	start(t, e, cfg, h)
	go func() { // nhảy qua mọi hạn retry; dừng khi test kết thúc
		for ctx := t.Context(); ctx.Err() == nil; time.Sleep(5 * time.Millisecond) {
			clock.Set(clock.Now().Add(time.Hour))
		}
	}()

	r := e.waitFor(t, "DEAD", func(r row) bool { return r.Status == "DEAD" })
	if r.Order != "FAILED" || r.Attempts != 3 || calls.Load() != 3 {
		t.Fatalf("order=%s attempts=%d calls=%d, want FAILED/3/3", r.Order, r.Attempts, calls.Load())
	}
	if r.LastErr == nil || *r.LastErr != "always broken" {
		t.Fatalf("last_error=%v", r.LastErr)
	}
}

func TestHandlerPanicCountsAsFailure(t *testing.T) {
	e := newEnv(t, 1)
	cfg := e.cfg(nil)
	cfg.MaxAttempts = 1
	start(t, e, cfg, handlerFunc(func(context.Context, Event) error { panic("kaboom") }))

	r := e.waitFor(t, "DEAD", func(r row) bool { return r.Status == "DEAD" })
	if r.LastErr == nil || *r.LastErr != "handler panic: kaboom" {
		t.Fatalf("last_error=%v", r.LastErr)
	}
}

func TestParallelWorkersHandleEachRowExactlyOnce(t *testing.T) {
	const n = 300
	e := newEnv(t, n)
	cfg := e.cfg(nil)
	cfg.Concurrency = 16
	var mu sync.Mutex
	seen := map[int64]int{}
	h := handlerFunc(func(_ context.Context, ev Event) error {
		mu.Lock()
		seen[ev.ID]++
		mu.Unlock()
		time.Sleep(time.Millisecond) // giữ job đủ lâu để các goroutine thật sự chồng nhau
		return nil
	})
	// Hai Worker độc lập (như hai process) tranh cùng một bảng.
	start(t, e, cfg, h)
	start(t, e, cfg, h)

	eventually(t, "mọi dòng DONE", func() bool {
		for _, r := range e.rows(t) {
			if r.Status != "DONE" {
				return false
			}
		}
		return true
	})
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != n {
		t.Fatalf("handled %d distinct rows, want %d", len(seen), n)
	}
	for id, c := range seen {
		if c != 1 {
			t.Fatalf("row %d handled %d times, want 1", id, c)
		}
	}
}

func TestExpiredLeaseFromDeadWorkerIsReclaimed(t *testing.T) {
	e := newEnv(t, 1)
	clock := newFakeClock()
	// Worker "chết" claim rồi biến mất, không bao giờ Mark.
	dead, err := e.outbox.ClaimBatch(context.Background(), 1, 30*time.Second, clock.Now())
	if err != nil || len(dead) != 1 {
		t.Fatalf("setup claim: %d %v", len(dead), err)
	}
	var calls atomic.Int32
	h := handlerFunc(func(context.Context, Event) error { calls.Add(1); return nil })
	start(t, e, e.cfg(clock), h)

	time.Sleep(30 * time.Millisecond)
	if calls.Load() != 0 {
		t.Fatal("lease còn hạn mà dòng đã bị nhận lại")
	}
	clock.Set(clock.Now().Add(31 * time.Second))
	r := e.waitFor(t, "DONE sau reclaim", func(r row) bool { return r.Status == "DONE" })
	if r.Attempts != 2 || r.Order != "PROCESSED" {
		t.Fatalf("attempts=%d order=%s, want 2/PROCESSED", r.Attempts, r.Order)
	}
}

func TestRowThatKeepsExpiringLeaseGoesDeadWithoutHandling(t *testing.T) {
	e := newEnv(t, 1)
	clock := newFakeClock()
	cfg := e.cfg(clock)
	cfg.MaxAttempts = 2
	for i := 0; i < 2; i++ { // 2 worker liên tiếp chết giữa chừng
		if evs, err := e.outbox.ClaimBatch(context.Background(), 1, time.Second, clock.Now()); err != nil || len(evs) != 1 {
			t.Fatalf("setup claim %d: %v", i, err)
		}
		clock.Set(clock.Now().Add(time.Minute))
	}
	var calls atomic.Int32
	start(t, e, cfg, handlerFunc(func(context.Context, Event) error { calls.Add(1); return nil }))

	r := e.waitFor(t, "DEAD", func(r row) bool { return r.Status == "DEAD" })
	if calls.Load() != 0 || r.Order != "FAILED" || r.Attempts != 3 {
		t.Fatalf("calls=%d order=%s attempts=%d, poison row phải bị chốt mà không chạy handler", calls.Load(), r.Order, r.Attempts)
	}
}

func TestShutdownWaitsForInFlightJobAndLosesNothing(t *testing.T) {
	e := newEnv(t, 5)
	cfg := e.cfg(nil)
	cfg.Concurrency = 1
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	h := handlerFunc(func(context.Context, Event) error {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		return nil
	})
	w, err := New(e.outbox, h, cfg, quiet)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()

	<-started
	cancel()
	select {
	case err := <-done:
		t.Fatalf("Run trả về (%v) khi job còn đang chạy", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("Run = %v, want nil", err)
	}

	if calls.Load() != 1 {
		t.Fatalf("sau shutdown handler chạy %d lần, want 1 (không nhận job mới)", calls.Load())
	}
	var done1, pending int
	for _, r := range e.rows(t) {
		switch r.Status {
		case "DONE":
			done1++
		case "PENDING":
			pending++
		default:
			t.Fatalf("dòng kẹt ở %s sau shutdown", r.Status)
		}
	}
	if done1 != 1 || pending != 4 {
		t.Fatalf("done=%d pending=%d, want 1/4", done1, pending)
	}
}

func TestShutdownTimeoutCancelsStuckJobAndReleasesRow(t *testing.T) {
	e := newEnv(t, 1)
	cfg := e.cfg(nil)
	cfg.ShutdownTimeout = 50 * time.Millisecond
	started := make(chan struct{})
	h := handlerFunc(func(ctx context.Context, _ Event) error {
		close(started)
		<-ctx.Done() // chỉ thoát khi worker ép huỷ sau ShutdownTimeout
		return ctx.Err()
	})
	w, err := New(e.outbox, h, cfg, quiet)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	<-started
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run không dừng sau ShutdownTimeout")
	}
	r := e.rows(t)[0]
	if r.Status != "PENDING" || r.Attempts != 1 || r.LastErr == nil {
		t.Fatalf("row=%+v, want PENDING được hẹn retry với last_error", r)
	}
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	good := Config{Concurrency: 1, MaxAttempts: 1, PollInterval: time.Millisecond, Lease: time.Second}
	cases := map[string]func(*Config){
		"concurrency": func(c *Config) { c.Concurrency = 0 },
		"attempts":    func(c *Config) { c.MaxAttempts = 0 },
		"poll":        func(c *Config) { c.PollInterval = 0 },
		"lease":       func(c *Config) { c.Lease = 0 },
	}
	for name, mut := range cases {
		t.Run(name, func(t *testing.T) {
			c := good
			mut(&c)
			if _, err := New(nil, SimulatedHandler{}, c, quiet); err == nil {
				t.Fatal("want error")
			}
		})
	}
	if _, err := New(nil, SimulatedHandler{}, good, quiet); err != nil {
		t.Fatalf("config hợp lệ bị từ chối: %v", err)
	}
}

func TestSimulatedHandler(t *testing.T) {
	ctx := context.Background()
	if err := (SimulatedHandler{}).Handle(ctx, Event{}); err != nil {
		t.Fatalf("FailRate 0 phải luôn thành công: %v", err)
	}
	if err := (SimulatedHandler{FailRate: 1}).Handle(ctx, Event{}); err == nil {
		t.Fatal("FailRate 1 phải luôn lỗi")
	}
	h := SimulatedHandler{FailRate: 0.3, Rand: func() float64 { return 0.29 }}
	if h.Handle(ctx, Event{}) == nil {
		t.Fatal("rand 0.29 < 0.3 phải lỗi")
	}
	h.Rand = func() float64 { return 0.3 }
	if err := h.Handle(ctx, Event{}); err != nil {
		t.Fatalf("rand 0.3 không < 0.3 phải thành công: %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := (SimulatedHandler{Delay: time.Hour}).Handle(cctx, Event{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Delay phải tôn trọng ctx: %v", err)
	}
}

func TestSanitizeErrorKeepsPostgresAcceptableText(t *testing.T) {
	long := errors.New(strings.Repeat("é", 800)) // 1600 byte: cắt ở 1000 sẽ rơi giữa rune
	got := sanitizeError(long)
	if !utf8.ValidString(got) || len(got) > maxLastErrorLen {
		t.Fatalf("valid=%v len=%d", utf8.ValidString(got), len(got))
	}
	if got := sanitizeError(errors.New("a\x00b")); got != "ab" {
		t.Fatalf("NUL phải bị loại, got %q", got)
	}
}
