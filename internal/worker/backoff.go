package worker

import "time"

// Backoff trả thời gian chờ trước lần thử kế tiếp sau lần thất bại thứ attempt (từ 1).
// Mũ cơ số 2 từ base, chặn trần ở max, rồi "equal jitter": nửa dưới cố định, nửa trên
// ngẫu nhiên, để nhiều job cùng lỗi không dồn về cùng một thời điểm mà vẫn giữ đáy tối
// thiểu. rnd phải trả giá trị trong [0, 1); ngoài khoảng bị kẹp lại. Không đọc đồng hồ
// hay nguồn random toàn cục nên test được bằng bảng.
func Backoff(attempt int, base, max time.Duration, rnd func() float64) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	exp := base
	for i := 1; i < attempt && exp < max; i++ {
		exp *= 2 // dừng ngay khi chạm trần nên không thể tràn int64
	}
	if exp > max {
		exp = max
	}
	r := rnd()
	switch {
	case r < 0:
		r = 0
	case r >= 1:
		r = 0.999999999
	}
	half := exp / 2
	return half + time.Duration(r*float64(half))
}
