package worker

import "time"

// Backoff returns the wait before the next try after the attempt-th failure (starting at 1).
// Exponential with base 2 from base, capped at max, then "equal jitter": the lower half is fixed, the upper half
// random, so many jobs failing together do not pile onto the same moment while a minimum floor is still kept.
// rnd must return a value in [0, 1); out-of-range values are clamped. It reads no clock
// or global random source, so it can be tested with a table.
func Backoff(attempt int, base, max time.Duration, rnd func() float64) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	exp := base
	for i := 1; i < attempt && exp < max; i++ {
		exp *= 2 // stop as soon as the cap is hit, so int64 cannot overflow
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
