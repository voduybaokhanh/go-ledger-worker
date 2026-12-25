package store_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/voduybaokhanh/go-ledger-worker/internal/store"
	"github.com/voduybaokhanh/go-ledger-worker/internal/testdb"
)

var t0 = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

type fixture struct {
	s      *store.Store
	orders *store.OrderRepo
	outbox *store.OutboxRepo
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	s := testdb.New(t)
	return fixture{s: s, orders: store.NewOrderRepo(s.Pool()), outbox: store.NewOutboxRepo(s.Pool())}
}

// seed creates n orders (along with n PENDING outbox rows, next_attempt_at = the DB's now()).
func (f fixture) seed(t *testing.T, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		_, _, err := f.orders.CreateOrder(context.Background(), store.CreateOrderInput{
			IdempotencyKey: fmt.Sprintf("seed-%d", i),
			RequestHash:    "h", CustomerID: "c", AmountCents: 100, Currency: "USD",
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func (f fixture) outboxRow(t *testing.T, id int64) (status string, attempts int, lastErr *string, next time.Time, locked *time.Time) {
	t.Helper()
	err := f.s.Pool().QueryRow(context.Background(),
		`SELECT status, attempts, last_error, next_attempt_at, locked_until FROM outbox WHERE id=$1`, id).
		Scan(&status, &attempts, &lastErr, &next, &locked)
	if err != nil {
		t.Fatal(err)
	}
	return
}

func (f fixture) orderStatus(t *testing.T, orderID string) string {
	t.Helper()
	var st string
	if err := f.s.Pool().QueryRow(context.Background(), `SELECT status FROM orders WHERE id=$1`, orderID).Scan(&st); err != nil {
		t.Fatal(err)
	}
	return st
}

// Postgres stores timestamptz to microsecond precision, so round before comparing.
func future() time.Time { return time.Now().Add(time.Hour).Truncate(time.Microsecond) }

func TestClaimBatchMarksProcessingWithLeaseAndAttempt(t *testing.T) {
	f := newFixture(t)
	f.seed(t, 3)
	now := future()

	evs, err := f.outbox.ClaimBatch(context.Background(), 2, 30*time.Second, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 {
		t.Fatalf("claimed %d, want 2 (limit)", len(evs))
	}
	for _, ev := range evs {
		status, attempts, _, _, locked := f.outboxRow(t, ev.ID)
		if status != "PROCESSING" || attempts != 1 || ev.Attempts != 1 {
			t.Fatalf("status=%s attempts=%d ev.Attempts=%d", status, attempts, ev.Attempts)
		}
		if locked == nil || !locked.Equal(now.Add(30*time.Second)) {
			t.Fatalf("locked_until=%v want %v", locked, now.Add(30*time.Second))
		}
		if ev.EventType != store.EventOrderCreated || ev.OrderID == "" || len(ev.Payload) == 0 {
			t.Fatalf("event is missing data: %+v", ev)
		}
	}
	// The next claim has only 1 PENDING row left.
	rest, err := f.outbox.ClaimBatch(context.Background(), 10, 30*time.Second, now)
	if err != nil || len(rest) != 1 {
		t.Fatalf("rest=%d err=%v want 1", len(rest), err)
	}
}

func TestClaimBatchSkipsRowsNotYetDue(t *testing.T) {
	f := newFixture(t)
	f.seed(t, 1)
	evs, err := f.outbox.ClaimBatch(context.Background(), 5, time.Minute, time.Now().Add(-time.Hour))
	if err != nil || len(evs) != 0 {
		t.Fatalf("evs=%d err=%v, want 0: next_attempt_at not reached yet", len(evs), err)
	}
}

func TestConcurrentClaimNeverReturnsSameRowTwice(t *testing.T) {
	f := newFixture(t)
	f.seed(t, 40)
	now := future()

	var mu sync.Mutex
	seen := map[int64]int{}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				evs, err := f.outbox.ClaimBatch(context.Background(), 3, time.Minute, now)
				if err != nil {
					t.Error(err)
					return
				}
				if len(evs) == 0 {
					return
				}
				mu.Lock()
				for _, ev := range evs {
					seen[ev.ID]++
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(seen) != 40 {
		t.Fatalf("claimed %d distinct rows, want 40", len(seen))
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("row %d claimed %d times", id, n)
		}
	}
}

func TestClaimBatchReclaimsExpiredLease(t *testing.T) {
	f := newFixture(t)
	f.seed(t, 1)
	now := future()
	first, _ := f.outbox.ClaimBatch(context.Background(), 1, 30*time.Second, now)
	if len(first) != 1 {
		t.Fatal("setup: want 1 claimed")
	}

	if again, _ := f.outbox.ClaimBatch(context.Background(), 1, 30*time.Second, now.Add(29*time.Second)); len(again) != 0 {
		t.Fatal("a lease that has not expired must not be reclaimed")
	}
	again, err := f.outbox.ClaimBatch(context.Background(), 1, 30*time.Second, now.Add(31*time.Second))
	if err != nil || len(again) != 1 {
		t.Fatalf("again=%d err=%v, want reclaim", len(again), err)
	}
	if again[0].ID != first[0].ID || again[0].Attempts != 2 {
		t.Fatalf("reclaim: %+v", again[0])
	}
}

func TestMarkDoneSetsOrderProcessed(t *testing.T) {
	f := newFixture(t)
	f.seed(t, 1)
	ev := mustClaimOne(t, f)

	if err := f.outbox.MarkDone(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	status, _, _, _, locked := f.outboxRow(t, ev.ID)
	if status != "DONE" || locked != nil {
		t.Fatalf("status=%s locked=%v", status, locked)
	}
	if st := f.orderStatus(t, ev.OrderID); st != "PROCESSED" {
		t.Fatalf("order status=%s want PROCESSED", st)
	}
}

func TestMarkRetryReschedulesAndRecordsError(t *testing.T) {
	f := newFixture(t)
	f.seed(t, 1)
	ev := mustClaimOne(t, f)
	next := time.Now().Add(10 * time.Minute).Truncate(time.Microsecond)

	if err := f.outbox.MarkRetry(context.Background(), ev, next, "boom"); err != nil {
		t.Fatal(err)
	}
	status, attempts, lastErr, gotNext, locked := f.outboxRow(t, ev.ID)
	if status != "PENDING" || attempts != 1 || locked != nil || !gotNext.Equal(next) {
		t.Fatalf("status=%s attempts=%d next=%v locked=%v", status, attempts, gotNext, locked)
	}
	if lastErr == nil || *lastErr != "boom" {
		t.Fatalf("last_error=%v", lastErr)
	}
	if st := f.orderStatus(t, ev.OrderID); st != "PENDING" {
		t.Fatalf("order must still be PENDING, got %s", st)
	}
}

func TestMarkDeadSetsOrderFailed(t *testing.T) {
	f := newFixture(t)
	f.seed(t, 1)
	ev := mustClaimOne(t, f)

	if err := f.outbox.MarkDead(context.Background(), ev, "gave up"); err != nil {
		t.Fatal(err)
	}
	status, _, lastErr, _, _ := f.outboxRow(t, ev.ID)
	if status != "DEAD" || lastErr == nil || *lastErr != "gave up" {
		t.Fatalf("status=%s last_error=%v", status, lastErr)
	}
	if st := f.orderStatus(t, ev.OrderID); st != "FAILED" {
		t.Fatalf("order status=%s want FAILED", st)
	}
}

// Worker dies, the row is reclaimed by another worker; the old worker coming back must not overwrite.
func TestMarkWithStaleClaimReturnsErrLeaseLost(t *testing.T) {
	f := newFixture(t)
	f.seed(t, 1)
	now := future()
	stale, _ := f.outbox.ClaimBatch(context.Background(), 1, time.Second, now)
	fresh, _ := f.outbox.ClaimBatch(context.Background(), 1, time.Minute, now.Add(2*time.Second))
	if len(stale) != 1 || len(fresh) != 1 {
		t.Fatal("setup")
	}

	if err := f.outbox.MarkDone(context.Background(), stale[0]); !errors.Is(err, store.ErrLeaseLost) {
		t.Fatalf("MarkDone stale err=%v want ErrLeaseLost", err)
	}
	if err := f.outbox.MarkDead(context.Background(), stale[0], "x"); !errors.Is(err, store.ErrLeaseLost) {
		t.Fatalf("MarkDead stale err=%v want ErrLeaseLost", err)
	}
	if st := f.orderStatus(t, stale[0].OrderID); st != "PENDING" {
		t.Fatalf("order was changed by the old claim: %s", st)
	}
	if err := f.outbox.MarkDone(context.Background(), fresh[0]); err != nil {
		t.Fatalf("the new claim must be able to write: %v", err)
	}
}

func mustClaimOne(t *testing.T, f fixture) store.OutboxEvent {
	t.Helper()
	evs, err := f.outbox.ClaimBatch(context.Background(), 1, time.Minute, future())
	if err != nil || len(evs) != 1 {
		t.Fatalf("claim: %d err=%v", len(evs), err)
	}
	return evs[0]
}
