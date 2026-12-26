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

func NewScheduler(e telemetry.Emitter, logger *slog.Logger) *Scheduler {
	return &Scheduler{emitter: e, logger: logger}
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
			outcome = recordError(ctx, runEmitter, attrs, errorType(err, panicked))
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

// RecordError counts a non-fatal collector error without changing run health.
// The emitter should be scoped to the tenant that encountered the error.
func RecordError(ctx context.Context, emitter telemetry.Emitter, id string, err error) {
	attrs := []telemetry.Attr{{Key: string(semconv.IoM7kniExporterCollectorNameKey), Value: id}}
	recordError(ctx, emitter, attrs, errorType(err, false))
}

func recordError(ctx context.Context, emitter telemetry.Emitter, attrs []telemetry.Attr, kind string) []telemetry.Attr {
	outcome := append(attrs[:len(attrs):len(attrs)], telemetry.Attr{Key: string(otelsemconv.ErrorTypeKey), Value: kind})
	_ = emitter.Counter(ctx, semconv.IoM7kniExporterCollectorErrorsName, 1, outcome...)
	return outcome
}

// errorType names an error from a fixed set, so that it is safe as a label.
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
