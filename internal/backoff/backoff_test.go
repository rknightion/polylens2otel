package backoff_test

import (
	"context"
	"errors"
	"math"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rknightion/polylens2otel/internal/backoff"
)

func TestExponential(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		min, max time.Duration
		attempt  int
		want     time.Duration
	}{
		{"first attempt", time.Second, 10 * time.Second, 1, time.Second},
		{"doubles below cap", time.Second, 10 * time.Second, 3, 4 * time.Second},
		{"clamps initial delay", 10 * time.Second, time.Second, 1, time.Second},
		{"caps before overflow", math.MaxInt64/2 + 1, math.MaxInt64, 2, math.MaxInt64},
		{"odd cap rounds half down", 2 * time.Nanosecond, 5 * time.Nanosecond, 2, 5 * time.Nanosecond},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := backoff.Exponential(tt.min, tt.max, tt.attempt); got != tt.want {
				t.Errorf("Exponential(%v, %v, %d) = %v, want %v", tt.min, tt.max, tt.attempt, got, tt.want)
			}
		})
	}
}

func TestSleep(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		cancel bool
		want   error
	}{
		{"timer elapses", false, nil},
		{"cancel while waiting", true, context.Canceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tt.cancel {
					timer := time.AfterFunc(time.Second, cancel)
					defer timer.Stop()
				}
				if err := backoff.Sleep(ctx, time.Hour); !errors.Is(err, tt.want) {
					t.Errorf("Sleep() = %v, want %v", err, tt.want)
				}
			})
		})
	}
}
