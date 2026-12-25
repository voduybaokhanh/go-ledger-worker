package store

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func sampleInput(key, hash string) CreateOrderInput {
	return CreateOrderInput{IdempotencyKey: key, RequestHash: hash, CustomerID: "c1", AmountCents: 1500, Currency: "USD"}
}

func count(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	if err := s.Pool().QueryRow(context.Background(), `SELECT count(*) FROM `+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestCreateOrderInsertsOrderAndOutbox(t *testing.T) {
	s := newTestStore(t)
	repo := NewOrderRepo(s.Pool())

	o, created, err := repo.CreateOrder(context.Background(), sampleInput("k1", "h1"))
	if err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	if o.ID == "" || o.Status != "PENDING" || o.AmountCents != 1500 || o.Currency != "USD" || o.CreatedAt.IsZero() {
		t.Fatalf("unexpected order %+v", o)
	}
	var evt, status string
	if err := s.Pool().QueryRow(context.Background(),
		`SELECT event_type, status FROM outbox WHERE order_id = $1`, o.ID).Scan(&evt, &status); err != nil {
		t.Fatal(err)
	}
	if evt != "order.created" || status != "PENDING" {
		t.Fatalf("outbox event=%q status=%q", evt, status)
	}
}

func TestCreateOrderReplayReturnsOriginal(t *testing.T) {
	s := newTestStore(t)
	repo := NewOrderRepo(s.Pool())
	ctx := context.Background()

	first, _, err := repo.CreateOrder(ctx, sampleInput("k1", "h1"))
	if err != nil {
		t.Fatal(err)
	}
	again, created, err := repo.CreateOrder(ctx, sampleInput("k1", "h1"))
	if err != nil || created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	if again.ID != first.ID {
		t.Fatalf("replay id %s != %s", again.ID, first.ID)
	}
	if n := count(t, s, "orders"); n != 1 {
		t.Fatalf("orders=%d", n)
	}
	if n := count(t, s, "outbox"); n != 1 {
		t.Fatalf("outbox=%d", n)
	}
}

func TestCreateOrderSameKeyDifferentPayloadIsRejected(t *testing.T) {
	s := newTestStore(t)
	repo := NewOrderRepo(s.Pool())
	ctx := context.Background()

	if _, _, err := repo.CreateOrder(ctx, sampleInput("k1", "h1")); err != nil {
		t.Fatal(err)
	}
	_, created, err := repo.CreateOrder(ctx, sampleInput("k1", "other"))
	if !errors.Is(err, ErrIdempotencyKeyReused) || created {
		t.Fatalf("created=%v err=%v", created, err)
	}
}

func TestCreateOrderConcurrentSameKeyCreatesOnce(t *testing.T) {
	s := newTestStore(t)
	repo := NewOrderRepo(s.Pool())
	ctx := context.Background()

	const workers = 8
	var wg sync.WaitGroup
	createdCount := make(chan bool, workers)
	ids := make(chan string, workers)
	errs := make(chan error, workers)
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			o, created, err := repo.CreateOrder(ctx, sampleInput("race", "h"))
			errs <- err
			createdCount <- created
			ids <- o.ID
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	close(createdCount)
	close(ids)

	for err := range errs {
		if err != nil {
			t.Fatalf("CreateOrder: %v", err)
		}
	}
	wins := 0
	for c := range createdCount {
		if c {
			wins++
		}
	}
	if wins != 1 {
		t.Fatalf("created=true count = %d, want 1", wins)
	}
	seen := map[string]bool{}
	for id := range ids {
		seen[id] = true
	}
	if len(seen) != 1 {
		t.Fatalf("distinct order ids = %d, want 1", len(seen))
	}
	if n := count(t, s, "orders"); n != 1 {
		t.Fatalf("orders=%d", n)
	}
	if n := count(t, s, "outbox"); n != 1 {
		t.Fatalf("outbox=%d", n)
	}
}

func TestCreateOrderNonPositiveAmountBlockedByCheck(t *testing.T) {
	s := newTestStore(t)
	repo := NewOrderRepo(s.Pool())

	for _, amt := range []int64{0, -5} {
		in := sampleInput("k-amt", "h")
		in.AmountCents = amt
		_, _, err := repo.CreateOrder(context.Background(), in)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Fatalf("amount %d: err=%v, want check_violation 23514", amt, err)
		}
	}
	if n := count(t, s, "outbox"); n != 0 {
		t.Fatalf("outbox=%d after failed create", n)
	}
}

func TestGetOrder(t *testing.T) {
	s := newTestStore(t)
	repo := NewOrderRepo(s.Pool())
	ctx := context.Background()

	created, _, err := repo.CreateOrder(ctx, sampleInput("k1", "h1"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetOrder(ctx, created.ID)
	if err != nil || got.ID != created.ID {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	if _, err := repo.GetOrder(ctx, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing id err=%v, want ErrNotFound", err)
	}
	// An id that is not a uuid must also be not found, not a 500 error.
	if _, err := repo.GetOrder(ctx, "not-a-uuid"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("malformed id err=%v, want ErrNotFound", err)
	}
}

func TestListOrdersPagination(t *testing.T) {
	s := newTestStore(t)
	repo := NewOrderRepo(s.Pool())
	ctx := context.Background()

	for i := 0; i < 5; i++ {
		if _, _, err := repo.CreateOrder(ctx, sampleInput("k"+string(rune('a'+i)), "h")); err != nil {
			t.Fatal(err)
		}
	}
	// mark 1 order PROCESSED to test the status filter
	if _, err := s.Pool().Exec(ctx, `UPDATE orders SET status='PROCESSED' WHERE idempotency_key='ka'`); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name      string
		p         ListParams
		wantLen   int
		wantTotal int
	}{
		{"default page size 20", ListParams{}, 5, 5},
		{"page 1 size 2", ListParams{Page: 1, PageSize: 2}, 2, 5},
		{"last page partial", ListParams{Page: 3, PageSize: 2}, 1, 5},
		{"past the last page", ListParams{Page: 9, PageSize: 2}, 0, 5},
		{"page <1 treated as 1", ListParams{Page: -3, PageSize: 2}, 2, 5},
		{"page size over 100 is clamped", ListParams{PageSize: 1000}, 5, 5},
		{"filter by status", ListParams{Status: "PROCESSED"}, 1, 1},
		{"status with no orders", ListParams{Status: "FAILED"}, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, total, err := repo.ListOrders(ctx, c.p)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != c.wantLen || total != c.wantTotal {
				t.Fatalf("len=%d total=%d, want %d/%d", len(got), total, c.wantLen, c.wantTotal)
			}
		})
	}
}

func TestNormalizeListParams(t *testing.T) {
	cases := []struct{ in, want ListParams }{
		{ListParams{}, ListParams{Page: 1, PageSize: 20}},
		{ListParams{Page: 2, PageSize: 100}, ListParams{Page: 2, PageSize: 100}},
		{ListParams{Page: 1, PageSize: 101}, ListParams{Page: 1, PageSize: 100}},
		{ListParams{Page: 0, PageSize: -1}, ListParams{Page: 1, PageSize: 20}},
	}
	for _, c := range cases {
		if got := c.in.normalized(); got != c.want {
			t.Errorf("normalized(%+v) = %+v, want %+v", c.in, got, c.want)
		}
	}
}
