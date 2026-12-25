package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrLeaseLost: dòng outbox không còn thuộc lần claim này (lease hết hạn và đã bị
// worker khác claim lại, hoặc đã được chốt). Caller bỏ kết quả của mình, không retry.
var ErrLeaseLost = errors.New("store: outbox lease lost")

// OutboxEvent là một dòng outbox đã được claim. Attempts là số lần claim tính cả lần
// này và đóng vai trò fencing token: Mark* chỉ ghi được khi nó còn khớp với DB.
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

// ClaimBatch lấy tối đa limit dòng đến hạn trong MỘT câu lệnh (một transaction):
// FOR UPDATE SKIP LOCKED để nhiều worker không bao giờ nhận cùng một dòng, rồi đặt
// PROCESSING + locked_until = now+lease và attempts+1.
//
// Dòng PROCESSING có locked_until <= now (worker chết giữa chừng) cũng được nhận lại,
// nên giao hàng là at-least-once: handler có thể chạy nhiều hơn một lần cho một event
// và phải idempotent. now do caller truyền vào để test điều khiển được đồng hồ.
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

// MarkDone chốt event DONE và đặt đơn PROCESSED trong cùng transaction.
func (r *OutboxRepo) MarkDone(ctx context.Context, ev OutboxEvent) error {
	return r.finish(ctx, ev, "PROCESSED",
		`UPDATE outbox SET status = 'DONE', locked_until = NULL, last_error = NULL, updated_at = now()
		 WHERE id = $1 AND status = 'PROCESSING' AND attempts = $2`)
}

// MarkDead chốt event DEAD (hết lượt retry) và đặt đơn FAILED trong cùng transaction.
func (r *OutboxRepo) MarkDead(ctx context.Context, ev OutboxEvent, lastError string) error {
	return r.finish(ctx, ev, "FAILED",
		`UPDATE outbox SET status = 'DEAD', locked_until = NULL, last_error = $3, updated_at = now()
		 WHERE id = $1 AND status = 'PROCESSING' AND attempts = $2`, lastError)
}

// MarkRetry trả event về PENDING, hẹn thử lại lúc nextAttemptAt.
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

// finish chạy update outbox (query nhận $1=id, $2=attempts, thêm args từ $3) rồi đổi trạng
// thái đơn trong cùng transaction: hoặc cả hai cùng đổi hoặc không gì đổi.
// 0 dòng outbox bị ảnh hưởng nghĩa là lease đã mất.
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
