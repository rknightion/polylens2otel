package phone

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"testing"

	lognoop "go.opentelemetry.io/otel/log/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/rknightion/polylens2otel/internal/collector"
	"github.com/rknightion/polylens2otel/internal/config"
	"github.com/rknightion/polylens2otel/internal/phoneclient"
	"github.com/rknightion/polylens2otel/internal/telemetry"
	"github.com/rknightion/polylens2otel/internal/telemetry/semconv"
)

func TestConfiguredPhoneIntervalsReachScheduler(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, yaml            string
		status, lines, config float64
	}{
		{"configured", "  phone_status: 17s\n  phone_lines: 18s\n  phone_config: 19s\n", 17, 18, 19},
		{"non_positive", "  phone_status: 0s\n  phone_lines: -1s\n  phone_config: 0s\n", 60, 60, 300},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte("phone:\n  enabled: true\ncollectors:\n"+tc.yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			registry := collector.NewRegistry()
			Register(collector.Deps{
				Config: cfg, Registry: registry,
				Services: map[string]any{ServiceTargets: []Target{{API: &fakeAPI{state: phoneclient.StateAPIDisabled}}}},
			})
			reader := sdkmetric.NewManualReader()
			provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
			t.Cleanup(func() {
				if err := provider.Shutdown(context.Background()); err != nil {
					t.Errorf("shut down meter provider: %v", err)
				}
			})
			emitter := telemetry.NewEmitter(provider.Meter("test"), lognoop.NewLoggerProvider().Logger("test"), tracenoop.NewTracerProvider().Tracer("test"))
			scheduler := collector.NewScheduler(emitter)
			registered := make(map[string]float64)
			for _, c := range registry.Entries() {
				registered[c.ID()] = c.Interval().Seconds()
				if err := scheduler.RunOnce(t.Context(), c); err != nil {
					t.Fatalf("run %s: %v", c.ID(), err)
				}
			}
			want := map[string]float64{
				"phone.status": tc.status, "phone.lines": tc.lines, "phone.config": tc.config,
				"phone.call_logs": 300, "phone.network_info": 300,
			}
			if !maps.Equal(registered, want) {
				t.Errorf("registered intervals (seconds) = %v, want %v", registered, want)
			}
			var exported metricdata.ResourceMetrics
			if err := reader.Collect(t.Context(), &exported); err != nil {
				t.Fatal(err)
			}
			got := make(map[string]float64)
			for _, scope := range exported.ScopeMetrics {
				for _, metric := range scope.Metrics {
					if metric.Name != semconv.CollectorExpectedIntervalName {
						continue
					}
					gauge, ok := metric.Data.(metricdata.Gauge[float64])
					if !ok {
						t.Fatalf("expected interval metric has type %T, want a gauge", metric.Data)
					}
					for _, p := range gauge.DataPoints {
						id, _ := p.Attributes.Value(semconv.IoM7kniExporterCollectorNameKey)
						got[id.AsString()] = p.Value
					}
				}
			}
			if !maps.Equal(got, want) {
				t.Errorf("emitted expected intervals (seconds) = %v, want %v", got, want)
			}
		})
	}
}
