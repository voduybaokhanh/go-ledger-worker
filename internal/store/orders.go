package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	// ErrNotFound: no matching record.
	ErrNotFound = errors.New("store: not found")
	// ErrIdempotencyKeyReused: same idempotency key but a different request_hash.
	ErrIdempotencyKeyReused = errors.New("store: idempotency key reused with a different payload")
)

const (
	defaultPageSize = 20
	maxPageSize     = 100

	// EventOrderCreated is the outbox event_type when an order is created.
	EventOrderCreated = "order.created"
)

type Order struct {
	ID             string
	IdempotencyKey string
	RequestHash    string
	CustomerID     string
	AmountCents    int64
	Currency       string
	Status         string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type CreateOrderInput struct {
	IdempotencyKey string
	RequestHash    string
	CustomerID     string
	AmountCents    int64
	Currency       string
}

type ListParams struct {
	Page     int    // 1-based; <1 is treated as 1
	PageSize int    // default 20, max 100
	Status   string // empty = all statuses
}

func (p ListParams) normalized() ListParams {
	if p.Page < 1 {
		p.Page = 1
	}
	if p.PageSize < 1 {
		p.PageSize = defaultPageSize
	}
	if p.PageSize > maxPageSize {
		p.PageSize = maxPageSize
	}
	return p
}

type OrderRepo struct {
	pool *pgxpool.Pool
}

func NewOrderRepo(pool *pgxpool.Pool) *OrderRepo { return &OrderRepo{pool: pool} }

const orderColumns = `id, idempotency_key, request_hash, customer_id, amount_cents, currency, status, created_at, updated_at`

func scanOrder(row pgx.Row) (Order, error) {
	var o Order
	err := row.Scan(&o.ID, &o.IdempotencyKey, &o.RequestHash, &o.CustomerID, &o.AmountCents,
		&o.Currency, &o.Status, &o.CreatedAt, &o.UpdatedAt)
	return o, err
}

// CreateOrder inserts the order + outbox in one transaction. Unique(idempotency_key)
// is the mechanism that picks the winner: ON CONFLICT DO NOTHING waits for the transaction holding the
// key to commit, so when no row is returned the original order is guaranteed to be readable.
func (r *OrderRepo) CreateOrder(ctx context.Context, in CreateOrderInput) (Order, bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Order{}, false, fmt.Errorf("store: begin create order: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	o, err := scanOrder(tx.QueryRow(ctx,
		`INSERT INTO orders (idempotency_key, request_hash, customer_id, amount_cents, currency)
		 VALUES ($1, $2, $3, $4, $5)
		 ON CONFLICT (idempotency_key) DO NOTHING
		 RETURNING `+orderColumns,
		in.IdempotencyKey, in.RequestHash, in.CustomerID, in.AmountCents, in.Currency))
	if errors.Is(err, pgx.ErrNoRows) {
		return r.replay(ctx, tx, in)
	}
	if err != nil {
		return Order{}, false, fmt.Errorf("store: insert order: %w", err)
	}

	payload, err := json.Marshal(map[string]any{
		"order_id":     o.ID,
		"customer_id":  o.CustomerID,
		"amount_cents": o.AmountCents,
		"currency":     o.Currency,
	})
	if err != nil {
		return Order{}, false, fmt.Errorf("store: marshal outbox payload: %w", err)
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO outbox (order_id, event_type, payload) VALUES ($1, $2, $3)`,
		o.ID, EventOrderCreated, payload); err != nil {
		return Order{}, false, fmt.Errorf("store: insert outbox: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Order{}, false, fmt.Errorf("store: commit create order: %w", err)
	}
	return o, true, nil
}

// replay handles an existing key: same payload returns the old order, a different one returns an error.
func (r *OrderRepo) replay(ctx context.Context, tx pgx.Tx, in CreateOrderInput) (Order, bool, error) {
	existing, err := scanOrder(tx.QueryRow(ctx,
		`SELECT `+orderColumns+` FROM orders WHERE idempotency_key = $1`, in.IdempotencyKey))
	if err != nil {
		return Order{}, false, fmt.Errorf("store: load existing order: %w", err)
	}
	if existing.RequestHash != in.RequestHash {
		return Order{}, false, ErrIdempotencyKeyReused
	}
	return existing, false, nil
}

func (r *OrderRepo) GetOrder(ctx context.Context, id string) (Order, error) {
	o, err := scanOrder(r.pool.QueryRow(ctx, `SELECT `+orderColumns+` FROM orders WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Order{}, ErrNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "22P02" { // invalid_text_representation: id is not a uuid
		return Order{}, ErrNotFound
	}
	if err != nil {
		return Order{}, fmt.Errorf("store: get order: %w", err)
	}
	return o, nil
}

// ListOrders returns one page of orders (newest first) and the total count matching the filter.
func (r *OrderRepo) ListOrders(ctx context.Context, p ListParams) ([]Order, int, error) {
	p = p.normalized()

	// Empty $1 = no filter; keeps one fixed SQL statement while still parameterized.
	var total int
	if err := r.pool.QueryRow(ctx,
		`SELECT count(*) FROM orders WHERE ($1 = '' OR status = $1)`, p.Status).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("store: count orders: %w", err)
	}

	rows, err := r.pool.Query(ctx,
		`SELECT `+orderColumns+` FROM orders WHERE ($1 = '' OR status = $1)
		 ORDER BY created_at DESC, id DESC LIMIT $2 OFFSET $3`,
		p.Status, p.PageSize, (p.Page-1)*p.PageSize)
	if err != nil {
		return nil, 0, fmt.Errorf("store: list orders: %w", err)
	}
	defer rows.Close()

	orders := []Order{}
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("store: scan order: %w", err)
		}
		orders = append(orders, o)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("store: iterate orders: %w", err)
	}
	return orders, total, nil
}
