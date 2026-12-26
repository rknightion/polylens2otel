package collector

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"sort"
	"testing"
	"time"

	lognoop "go.opentelemetry.io/otel/log/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/rknightion/polylens2otel/internal/telemetry"
)

type errCollector struct{ err error }

func (*errCollector) ID() string                                         { return "stub" }
func (*errCollector) Interval() time.Duration                            { return time.Minute }
func (c *errCollector) Collect(context.Context, telemetry.Emitter) error { return c.err }

// The expected names, units and attributes are those of the shared registry in rknightion/.github,
// written out here so that the test does not read them from the code under test.
func TestRunOnceRecordsSharedExporterMetrics(t *testing.T) {
	const (
		lastSuccess = "io.m7kni.exporter.collector.last_success.timestamp"
		duration    = "io.m7kni.exporter.collector.duration"
		errorCount  = "io.m7kni.exporter.collector.errors"
	)
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	s := NewScheduler(telemetry.NewEmitter(provider.Meter("test"), lognoop.NewLoggerProvider().Logger("test"), tracenoop.NewTracerProvider().Tracer("test")), slog.Default())
	collect := func() map[string]metricdata.Metrics {
		var rm metricdata.ResourceMetrics
		if err := reader.Collect(context.Background(), &rm); err != nil {
			t.Fatal(err)
		}
		out := map[string]metricdata.Metrics{}
		for _, scope := range rm.ScopeMetrics {
			for _, m := range scope.Metrics {
				out[m.Name] = m
			}
		}
		return out
	}
	keys := func(kv []string) []string { sort.Strings(kv); return kv }

	c := &errCollector{err: errors.New("upstream said no")}
	_ = s.RunOnce(context.Background(), c)
	got := collect()
	if _, ok := got[lastSuccess]; ok {
		t.Fatal("last success reported before the first success")
	}
	errs := got[errorCount].Data.(metricdata.Sum[float64])
	if got[errorCount].Unit != "{error}" || len(errs.DataPoints) != 1 || errs.DataPoints[0].Value != 1 {
		t.Fatalf("errors = %+v", got[errorCount])
	}
	var errAttrs []string
	for _, kv := range errs.DataPoints[0].Attributes.ToSlice() {
		errAttrs = append(errAttrs, string(kv.Key)+"="+kv.Value.AsString())
	}
	want := []string{"error.type=_OTHER", "io.m7kni.exporter.collector.name=stub"}
	if !reflect.DeepEqual(keys(errAttrs), want) {
		t.Errorf("error attributes = %v, want %v", errAttrs, want)
	}

	c.err = nil
	before := float64(time.Now().Unix())
	_ = s.RunOnce(context.Background(), c)
	succeeded := collect()[lastSuccess]
	points := succeeded.Data.(metricdata.Gauge[float64]).DataPoints
	if succeeded.Unit != "s" || len(points) != 1 || points[0].Value < before || points[0].Attributes.Len() != 1 {
		t.Fatalf("last success = %+v", succeeded)
	}
	first := points[0].Value

	c.err = context.DeadlineExceeded
	_ = s.RunOnce(context.Background(), c)
	got = collect()
	if again := got[lastSuccess].Data.(metricdata.Gauge[float64]).DataPoints; len(again) != 1 || again[0].Value != first {
		t.Errorf("a failed run changed the last success: %+v", again)
	}
	histogram := got[duration].Data.(metricdata.Histogram[float64])
	var outcomes []string
	for _, p := range histogram.DataPoints {
		errorType, _ := p.Attributes.Value("error.type")
		name, _ := p.Attributes.Value("io.m7kni.exporter.collector.name")
		if p.Count != 1 || name.AsString() != "stub" {
			t.Errorf("duration point = %+v", p)
		}
		outcomes = append(outcomes, errorType.AsString())
	}
	if want := []string{"", "_OTHER", "timeout"}; got[duration].Unit != "s" || !reflect.DeepEqual(keys(outcomes), want) {
		t.Errorf("duration error.type values = %v, want %v", outcomes, want)
	}
}
