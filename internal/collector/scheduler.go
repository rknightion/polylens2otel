package collector

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	otelsemconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"github.com/rknightion/polylens2otel/internal/telemetry"
	"github.com/rknightion/polylens2otel/internal/telemetry/semconv"
)

type Scheduler struct {
	emitter telemetry.Emitter
	logger  *slog.Logger
}

func NewScheduler(e telemetry.Emitter) *Scheduler {
	return &Scheduler{emitter: e, logger: slog.Default()}
}
func (s *Scheduler) Run(ctx context.Context, r *Registry) error {
	var wg sync.WaitGroup
	for _, c := range r.Entries() {
		wg.Add(1)
		go func(c Collector) { defer wg.Done(); s.loop(ctx, c) }(c)
	}
	wg.Wait()
	return ctx.Err()
}
func (s *Scheduler) loop(ctx context.Context, c Collector) {
	_ = s.RunOnce(ctx, c)
	t := time.NewTicker(c.Interval())
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_ = s.RunOnce(ctx, c)
		}
	}
}
func (s *Scheduler) RunOnce(ctx context.Context, c Collector) (err error) {
	started := time.Now()
	attrs := []telemetry.Attr{{Key: string(semconv.IoM7kniExporterCollectorNameKey), Value: c.ID()}}
	// Scope run telemetry without changing how collectors route the data they collect.
	runEmitter := s.emitter
	if scoped, ok := c.(interface{ TenantID() string }); ok {
		runEmitter = runEmitter.WithTenant(scoped.TenantID())
	}
	spanCtx, end := runEmitter.StartSpan(ctx, "collector."+c.ID(), attrs...)
	success := 0.0
	panicked := false
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("collector %s panic: %v", c.ID(), v)
			panicked = true
		}
		if err == nil {
			success = 1
			_ = runEmitter.Gauge(ctx, semconv.IoM7kniExporterCollectorLastSuccessTimestampName, float64(time.Now().UnixNano())/1e9, attrs...)
		}
		outcome := attrs
		if err != nil {
			outcome = append(outcome[:len(outcome):len(outcome)], telemetry.Attr{Key: string(otelsemconv.ErrorTypeKey), Value: errorType(err, panicked)})
			_ = runEmitter.Counter(ctx, semconv.IoM7kniExporterCollectorErrorsName, 1, outcome...)
		}
		_ = runEmitter.Histogram(ctx, semconv.IoM7kniExporterCollectorDurationName, time.Since(started).Seconds(), outcome...)
		_ = runEmitter.Gauge(ctx, semconv.CollectorAvailabilityName, success, attrs...)
		_ = runEmitter.Gauge(ctx, semconv.CollectorExpectedIntervalName, c.Interval().Seconds(), attrs...)
		end(err)
		if err != nil {
			s.logger.Warn("collector run failed", "collector", c.ID(), "error", err)
		}
	}()
	return c.Collect(spanCtx, s.emitter)
}

// errorType names a failed run's error.type from a fixed set, so that it is safe as a label.
func errorType(err error, panicked bool) string {
	var netErr net.Error
	switch {
	case panicked:
		return "panic"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "timeout"
	default:
		return otelsemconv.ErrorTypeOther.Value.AsString()
	}
}
