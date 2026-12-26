package phone

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	lognoop "go.opentelemetry.io/otel/log/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/rknightion/polylens2otel/internal/collector"
	"github.com/rknightion/polylens2otel/internal/phoneclient"
	"github.com/rknightion/polylens2otel/internal/telemetry"
)

func TestStatusExportsCumulativePacketCounts(t *testing.T) {
	t.Parallel()
	apiA := &fakeAPI{state: phoneclient.StateOK}
	apiB := &fakeAPI{state: phoneclient.StateOK}
	status := NewStatus([]Target{
		{Device: telemetry.Device{ID: "device-a"}, API: apiA},
		{Device: telemetry.Device{ID: "device-b"}, API: apiB},
	}, time.Second)
	exports := make(packetExports, 1)
	reader := sdkmetric.NewPeriodicReader(exports, sdkmetric.WithInterval(time.Hour))
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() {
		if err := provider.Shutdown(context.Background()); err != nil {
			t.Errorf("shutdown meter provider: %v", err)
		}
	})
	emitter := telemetry.NewEmitter(provider.Meter("test"), lognoop.NewLoggerProvider().Logger("test"), tracenoop.NewTracerProvider().Tracer("test"))
	scheduler := collector.NewScheduler(emitter, slog.Default())
	ctx := t.Context()

	steps := []struct {
		name    string
		packets [4]string  // device A RX/TX, then device B RX/TX
		want    [4]float64 // cumulative exports in the same order
		wantErr string
	}{
		{name: "first", packets: [4]string{"100", "40", "7", "0"}, want: [4]float64{100, 40, 7, 0}},
		{name: "unchanged", packets: [4]string{"100", "40", "7", "0"}, want: [4]float64{100, 40, 7, 0}},
		{name: "rising", packets: [4]string{"125", "49", "10", "2"}, want: [4]float64{125, 49, 10, 2}},
		// Device B still exports when validation of device A fails.
		{name: "failed", packets: [4]string{"160", "invalid", "12", "6"}, want: [4]float64{125, 49, 12, 6}, wantErr: "transmitted packet count"},
		{name: "recovered", packets: [4]string{"168", "55", "12", "6"}, want: [4]float64{168, 55, 12, 6}},
		{name: "reset", packets: [4]string{"3", "59", "18", "1"}, want: [4]float64{171, 59, 18, 7}},
		{name: "after reset", packets: [4]string{"9", "59", "18", "4"}, want: [4]float64{177, 59, 18, 10}},
	}
	type series struct{ device, direction string }
	keys := [...]series{{"device-a", "rx"}, {"device-a", "tx"}, {"device-b", "rx"}, {"device-b", "tx"}}
	for _, step := range steps {
		apiA.networkStats = phoneclient.NetworkStats{UpTime: "0 day 0:01:00", RxPackets: step.packets[0], TxPackets: step.packets[1]}
		apiB.networkStats = phoneclient.NetworkStats{UpTime: "0 day 0:01:00", RxPackets: step.packets[2], TxPackets: step.packets[3]}
		err := scheduler.RunOnce(ctx, status)
		if step.wantErr == "" && err != nil || step.wantErr != "" && (err == nil || !strings.Contains(err.Error(), step.wantErr)) {
			t.Fatalf("%s: poll error = %v, want %q", step.name, err, step.wantErr)
		}
		if err := provider.ForceFlush(ctx); err != nil {
			t.Fatalf("%s: export metrics: %v", step.name, err)
		}
		var points []metricdata.DataPoint[float64]
		select {
		case points = <-exports:
		default:
			t.Fatalf("%s: no packet export after flush", step.name)
		}
		if len(points) != len(keys) {
			t.Fatalf("%s: exported %d packet series, want %d", step.name, len(points), len(keys))
		}
		got := make(map[series]float64, len(points))
		for _, point := range points {
			device, _ := point.Attributes.Value("device.id")
			direction, _ := point.Attributes.Value("direction")
			got[series{device.AsString(), direction.AsString()}] = point.Value
		}
		for i, key := range keys {
			if total, ok := got[key]; !ok {
				t.Errorf("%s: missing packet series for %s/%s", step.name, key.device, key.direction)
			} else if total != step.want[i] {
				t.Errorf("%s: cumulative packets for %s/%s = %v, want %v", step.name, key.device, key.direction, total, step.want[i])
			}
		}
	}
}

// packetExports captures the SDK's aggregated payload at the exporter boundary.
type packetExports chan []metricdata.DataPoint[float64]

func (packetExports) Temporality(k sdkmetric.InstrumentKind) metricdata.Temporality {
	return sdkmetric.DefaultTemporalitySelector(k)
}
func (packetExports) Aggregation(k sdkmetric.InstrumentKind) sdkmetric.Aggregation {
	return sdkmetric.DefaultAggregationSelector(k)
}
func (packetExports) ForceFlush(ctx context.Context) error { return ctx.Err() }
func (packetExports) Shutdown(ctx context.Context) error   { return ctx.Err() }
func (e packetExports) Export(ctx context.Context, rm *metricdata.ResourceMetrics) error {
	for _, scope := range rm.ScopeMetrics {
		for _, metric := range scope.Metrics {
			if metric.Name != "polyphone.network.packets" {
				continue
			}
			sum, ok := metric.Data.(metricdata.Sum[float64])
			if !ok || !sum.IsMonotonic || sum.Temporality != metricdata.CumulativeTemporality {
				return fmt.Errorf("packet metric is not a monotonic cumulative sum: %+v", metric.Data)
			}
			select {
			case e <- slices.Clone(sum.DataPoints):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			default:
				return fmt.Errorf("previous packet export was not read")
			}
		}
	}
	return fmt.Errorf("packet metric missing from export")
}
