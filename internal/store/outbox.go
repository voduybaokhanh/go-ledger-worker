package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrLeaseLost: the outbox row no longer belongs to this claim (the lease expired and it was claimed
// again by another worker, or it was already finalized). The caller discards its result, no retry.
var ErrLeaseLost = errors.New("store: outbox lease lost")

// OutboxEvent is one claimed outbox row. Attempts is the number of claims including
// this one and acts as a fencing token: Mark* only writes while it still matches the DB.
type OutboxEvent struct {
	ID        int64
	OrderID   string
	EventType string
	Payload   []byte
	Attempts  int
}

type OutboxRepo struct {
	pool *pgxpool.Pool
}

func NewOutboxRepo(pool *pgxpool.Pool) *OutboxRepo { return &OutboxRepo{pool: pool} }

// ClaimBatch takes up to limit due rows in ONE statement (one transaction):
// FOR UPDATE SKIP LOCKED so multiple workers never receive the same row, then sets
// PROCESSING + locked_until = now+lease and attempts+1.
//
// PROCESSING rows with locked_until <= now (worker died midway) are also claimed again,
// so delivery is at-least-once: a handler may run more than once for an event
// and must be idempotent. now is passed in by the caller so tests can control the clock.
func (r *OutboxRepo) ClaimBatch(ctx context.Context, limit int, lease time.Duration, now time.Time) ([]OutboxEvent, error) {
	rows, err := r.pool.Query(ctx, `
		WITH picked AS (
			SELECT id FROM outbox
			WHERE (status = 'PENDING' AND next_attempt_at <= $1)
			   OR (status = 'PROCESSING' AND locked_until <= $1)
			ORDER BY next_attempt_at, id
			LIMIT $2
			FOR UPDATE SKIP LOCKED)
		UPDATE outbox o
		SET status = 'PROCESSING', locked_until = $3, attempts = o.attempts + 1, updated_at = now()
		FROM picked
		WHERE o.id = picked.id
		RETURNING o.id, o.order_id, o.event_type, o.payload, o.attempts`,
		now, limit, now.Add(lease))
	if err != nil {
		return nil, fmt.Errorf("store: claim outbox batch: %w", err)
	}
	defer rows.Close()

	var evs []OutboxEvent
	for rows.Next() {
		var ev OutboxEvent
		if err := rows.Scan(&ev.ID, &ev.OrderID, &ev.EventType, &ev.Payload, &ev.Attempts); err != nil {
			return nil, fmt.Errorf("store: scan outbox event: %w", err)
		}
		evs = append(evs, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate outbox batch: %w", err)
	}
	return evs, nil
}

// MarkDone finalizes the event as DONE and sets the order to PROCESSED in the same transaction.
func (r *OutboxRepo) MarkDone(ctx context.Context, ev OutboxEvent) error {
	return r.finish(ctx, ev, "PROCESSED",
		`UPDATE outbox SET status = 'DONE', locked_until = NULL, last_error = NULL, updated_at = now()
		 WHERE id = $1 AND status = 'PROCESSING' AND attempts = $2`)
}

// MarkDead finalizes the event as DEAD (retries exhausted) and sets the order to FAILED in the same transaction.
func (r *OutboxRepo) MarkDead(ctx context.Context, ev OutboxEvent, lastError string) error {
	return r.finish(ctx, ev, "FAILED",
		`UPDATE outbox SET status = 'DEAD', locked_until = NULL, last_error = $3, updated_at = now()
		 WHERE id = $1 AND status = 'PROCESSING' AND attempts = $2`, lastError)
}

// MarkRetry returns the event to PENDING, scheduling a retry at nextAttemptAt.
func (r *OutboxRepo) MarkRetry(ctx context.Context, ev OutboxEvent, nextAttemptAt time.Time, lastError string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE outbox
		SET status = 'PENDING', locked_until = NULL, next_attempt_at = $3, last_error = $4, updated_at = now()
		WHERE id = $1 AND status = 'PROCESSING' AND attempts = $2`,
		ev.ID, ev.Attempts, nextAttemptAt, lastError)
	if err != nil {
		return fmt.Errorf("store: mark outbox %d retry: %w", ev.ID, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

// finish runs the outbox update (query takes $1=id, $2=attempts, extra args from $3) then changes the order
// status in the same transaction: either both change or nothing does.
// 0 outbox rows affected means the lease was lost.
func (r *OutboxRepo) finish(ctx context.Context, ev OutboxEvent, orderStatus, query string, args ...any) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("store: begin finish outbox %d: %w", ev.ID, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, query, append([]any{ev.ID, ev.Attempts}, args...)...)
	if err != nil {
		return fmt.Errorf("store: finish outbox %d: %w", ev.ID, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	if _, err := tx.Exec(ctx, `UPDATE orders SET status = $2, updated_at = now() WHERE id = $1`, ev.OrderID, orderStatus); err != nil {
		return fmt.Errorf("store: update order %s to %s: %w", ev.OrderID, orderStatus, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("store: commit finish outbox %d: %w", ev.ID, err)
	}
	return nil
}
