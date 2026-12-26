// Package backoff provides timing primitives for Lens retries and reconnects.
package backoff

import (
	"context"
	"time"
)

// Exponential starts at min on attempt one and doubles up to max.
func Exponential(min, max time.Duration, attempt int) time.Duration {
	d := min
	for range attempt - 1 {
		if d >= max/2 {
			return max
		}
		d *= 2
	}
	if d > max {
		return max
	}
	return d
}

// Sleep waits for d or returns the context error if ctx is cancelled first.
func Sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
