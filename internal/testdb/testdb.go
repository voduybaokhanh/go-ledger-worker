// Package testdb cấp cho mỗi test một schema Postgres riêng đã migrate, để các
// package test chạy song song trên cùng DB mà không giẫm TRUNCATE lên nhau.
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/voduybaokhanh/go-ledger-worker/internal/store"
)

// New bỏ qua test khi thiếu TEST_DATABASE_URL; schema bị DROP khi test kết thúc.
func New(tb testing.TB) *store.Store {
	tb.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		tb.Skip("TEST_DATABASE_URL not set; skipping postgres integration test")
	}
	ctx := context.Background()

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		tb.Fatalf("admin pool: %v", err)
	}
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		tb.Fatal(err)
	}
	schema := "t_" + hex.EncodeToString(buf)
	if _, err := admin.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		tb.Fatalf("create schema: %v", err)
	}
	tb.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), `DROP SCHEMA `+schema+` CASCADE`)
		admin.Close()
	})

	u, err := url.Parse(dsn)
	if err != nil {
		tb.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()

	s, err := store.New(ctx, u.String())
	if err != nil {
		tb.Fatalf("store.New: %v", err)
	}
	tb.Cleanup(s.Close)
	if err := s.Migrate(ctx); err != nil {
		tb.Fatalf("Migrate: %v", err)
	}
	return s
}

// SeedOutbox chèn n đơn kèm n dòng outbox PENDING (đến hạn ngay) bằng 2 câu SQL,
// đủ nhanh cho benchmark hàng chục nghìn dòng.
func SeedOutbox(tb testing.TB, s *store.Store, n int) {
	tb.Helper()
	ctx := context.Background()
	if _, err := s.Pool().Exec(ctx, `
		INSERT INTO orders (idempotency_key, request_hash, customer_id, amount_cents, currency)
		SELECT 'seed-' || g, 'h', 'cust', 100, 'USD' FROM generate_series(1, $1) g`, n); err != nil {
		tb.Fatalf("seed orders: %v", err)
	}
	if _, err := s.Pool().Exec(ctx, `
		INSERT INTO outbox (order_id, event_type, payload)
		SELECT id, 'order.created', jsonb_build_object('order_id', id) FROM orders`); err != nil {
		tb.Fatalf("seed outbox: %v", err)
	}
}
