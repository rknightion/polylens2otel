package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	lognoop "go.opentelemetry.io/otel/log/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/rknightion/polylens2otel/internal/collector"
	"github.com/rknightion/polylens2otel/internal/config"
	"github.com/rknightion/polylens2otel/internal/telemetry"
)

func TestCDRHealthIsolatedByTenant(t *testing.T) {
	const failed, healthy = "tenant-a", "tenant-b"
	reader := sdkmetric.NewManualReader()
	meter := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	spans := tracetest.NewSpanRecorder()
	tracer := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	t.Cleanup(func() {
		if err := errors.Join(meter.Shutdown(context.Background()), tracer.Shutdown(context.Background())); err != nil {
			t.Errorf("shut down telemetry providers: %v", err)
		}
	})
	base := telemetry.NewEmitter(meter.Meter("test"), lognoop.NewLoggerProvider().Logger("test"), tracer.Tracer("test"))
	cfg := &config.Config{
		Lens:       config.LensConfig{Tenants: []string{failed, healthy}},
		State:      config.StateConfig{Dir: t.TempDir()},
		Collectors: config.CollectorConfig{LensCDR: 3 * time.Minute, SelfObs: 2 * time.Minute},
	}
	emitter := newTenantEmitter(base, cfg.Lens.Tenants)
	registry := collector.NewRegistry()
	registerAll(collector.Deps{
		Config: cfg, Registry: registry, Emitter: emitter,
		Services: map[string]any{"lensclient": cdrHealthQuery{failedTenant: failed}},
	})

	scheduler := collector.NewScheduler(emitter, slog.Default())
	runErrors := 0
	for _, c := range registry.Entries() {
		if err := scheduler.RunOnce(t.Context(), c); err != nil {
			if !errors.Is(err, errCDRUnavailable) {
				t.Fatalf("unexpected collector error: %v", err)
			}
			runErrors++
		}
	}
	if runErrors != 1 {
		t.Fatalf("failed runs = %d, want 1", runErrors)
	}

	const (
		cdr          = "lens.cdr"
		process      = "selfobs.internal"
		availability = "polylens2otel.collector.availability"
		lastSuccess  = "io.m7kni.exporter.collector.last_success.timestamp"
		interval     = "polylens2otel.collector.expected_interval"
		errorCount   = "io.m7kni.exporter.collector.errors"
		duration     = "io.m7kni.exporter.collector.duration"
	)
	type series struct{ collector, tenant, errorType string }
	want := map[string]map[series]float64{
		availability: {{cdr, failed, ""}: 0, {cdr, healthy, ""}: 1, {process, failed, ""}: 1, {process, healthy, ""}: 1},
		lastSuccess:  {{cdr, healthy, ""}: 1, {process, failed, ""}: 1, {process, healthy, ""}: 1},
		interval:     {{cdr, failed, ""}: 180, {cdr, healthy, ""}: 180, {process, failed, ""}: 120, {process, healthy, ""}: 120},
		errorCount:   {{cdr, failed, "_OTHER"}: 1},
		duration:     {{cdr, failed, "_OTHER"}: 1, {cdr, healthy, ""}: 1, {process, failed, ""}: 1, {process, healthy, ""}: 1},
	}
	var exported metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &exported); err != nil {
		t.Fatal(err)
	}
	got := make(map[string]map[series]float64)
	for _, scope := range exported.ScopeMetrics {
		for _, m := range scope.Metrics {
			if _, ok := want[m.Name]; !ok {
				continue
			}
			points := make(map[series]float64)
			record := func(attrs attribute.Set, value float64) {
				name, _ := attrs.Value("io.m7kni.exporter.collector.name")
				tenant, _ := attrs.Value("tenant.id")
				errType, _ := attrs.Value("error.type")
				if m.Name == lastSuccess && value > 0 {
					value = 1 // The presence of a valid timestamp matters, not its exact time.
				}
				points[series{name.AsString(), tenant.AsString(), errType.AsString()}] = value
			}
			switch data := m.Data.(type) {
			case metricdata.Gauge[float64]:
				for _, p := range data.DataPoints {
					record(p.Attributes, p.Value)
				}
			case metricdata.Sum[float64]:
				for _, p := range data.DataPoints {
					record(p.Attributes, p.Value)
				}
			case metricdata.Histogram[float64]:
				for _, p := range data.DataPoints {
					record(p.Attributes, float64(p.Count))
				}
			}
			got[m.Name] = points
		}
	}
	for name, points := range want {
		if !maps.Equal(got[name], points) {
			t.Errorf("%s tenant series = %v, want %v", name, got[name], points)
		}
	}

	type spanKey struct {
		name, tenant string
		status       codes.Code
	}
	gotSpans := make(map[spanKey]int)
	for _, span := range spans.Ended() {
		attrs := attribute.NewSet(span.Attributes()...)
		tenant, _ := attrs.Value("tenant.id")
		gotSpans[spanKey{span.Name(), tenant.AsString(), span.Status().Code}]++
	}
	wantSpans := map[spanKey]int{
		{"collector.lens.cdr", failed, codes.Error}:          1,
		{"collector.lens.cdr", healthy, codes.Unset}:         1,
		{"collector.selfobs.internal", failed, codes.Unset}:  1,
		{"collector.selfobs.internal", healthy, codes.Unset}: 1,
	}
	if !maps.Equal(gotSpans, wantSpans) {
		t.Errorf("collector spans = %v, want %v", gotSpans, wantSpans)
	}
}

var errCDRUnavailable = errors.New("synthetic CDR query failure")

type cdrHealthQuery struct{ failedTenant string }

func (q cdrHealthQuery) Query(_ context.Context, _ string, vars, out any) error {
	if vars.(map[string]any)["tenantID"] == q.failedTenant {
		return errCDRUnavailable
	}
	return json.Unmarshal([]byte(`{"meetingRecordLists":{"pageInfo":{"hasNextPage":false},"edges":[]}}`), out)
}
