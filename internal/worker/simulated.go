package worker

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"
)

// ErrSimulatedFailure là lỗi SimulatedHandler trả khi "hệ thống ngoài" giả lập bị lỗi.
var ErrSimulatedFailure = errors.New("simulated external system failure")

// SimulatedHandler mô phỏng một hệ thống ngoài (không có I/O thật) để chạy end-to-end,
// test và benchmark. Giá trị zero luôn thành công ngay lập tức.
type SimulatedHandler struct {
	FailRate float64        // xác suất lỗi mỗi lần gọi, 0..1
	Delay    time.Duration  // độ trễ giả lập, tôn trọng ctx; 0 = không chờ
	Rand     func() float64 // nil = math/rand/v2; inject để test tất định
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
