package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	lognoop "go.opentelemetry.io/otel/log/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/rknightion/polylens2otel/internal/collector"
	"github.com/rknightion/polylens2otel/internal/collectors/phone"
	"github.com/rknightion/polylens2otel/internal/config"
	"github.com/rknightion/polylens2otel/internal/phoneclient"
	"github.com/rknightion/polylens2otel/internal/telemetry"
	"github.com/rknightion/polylens2otel/internal/telemetry/semconv"
)

func TestPhoneProbeErrorsDoNotFailCollection(t *testing.T) {
	t.Parallel()
	const failed, healthy = "tenant-a", "tenant-b"
	reader := sdkmetric.NewManualReader()
	meter := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() {
		if err := meter.Shutdown(context.Background()); err != nil {
			t.Errorf("shut down meter provider: %v", err)
		}
	})
	base := telemetry.NewEmitter(meter.Meter("test"), lognoop.NewLoggerProvider().Logger("test"), tracenoop.NewTracerProvider().Tracer("test"))
	emitter := newTenantEmitter(base, []string{failed, healthy})
	cfg := &config.Config{Phone: config.PhoneConfig{Enabled: true, ConfigParams: []string{"reg.1.address"}}}
	targets := []phone.Target{
		{TenantID: failed, Device: telemetry.Device{ID: "failed-a"}, API: phoneProbeAPI{phoneclient.StateUnreachable, errors.New("synthetic transport failure")}},
		{TenantID: failed, Device: telemetry.Device{ID: "failed-b"}, API: phoneProbeAPI{phoneclient.StateUnreachable, errors.New("synthetic response failure")}},
		{TenantID: healthy, Device: telemetry.Device{ID: "disabled"}, API: phoneProbeAPI{state: phoneclient.StateAPIDisabled}},
		{TenantID: healthy, Device: telemetry.Device{ID: "auth-failed"}, API: phoneProbeAPI{state: phoneclient.StateAuthFailed}},
		{TenantID: healthy, Device: telemetry.Device{ID: "unreachable"}, API: phoneProbeAPI{state: phoneclient.StateUnreachable}},
		{TenantID: healthy, Device: telemetry.Device{ID: "healthy"}, API: phoneProbeAPI{state: phoneclient.StateOK}},
	}
	registry := collector.NewRegistry()
	phone.Register(collector.Deps{Config: cfg, Registry: registry, Services: map[string]any{phone.ServiceTargets: targets}})
	scheduler := collector.NewScheduler(emitter, slog.Default())
	for _, c := range registry.Entries() {
		if err := scheduler.RunOnce(t.Context(), c); err != nil {
			t.Fatalf("%s failed the collection: %v", c.ID(), err)
		}
	}

	wantWork := map[string]float64{
		semconv.PolyphoneUptimeSecondsName: 60, semconv.PolyphoneLinesTotalName: 1,
		semconv.PolyphoneConfigParamSourceName: 1, semconv.PolyphoneCallsName: 1, semconv.PolyphoneNetworkInfoName: 1,
	}
	type series struct{ collector, tenant, errorType string }
	wantErrors, wantAvailability := make(map[series]float64), make(map[series]float64)
	for _, id := range []string{"phone.status", "phone.lines", "phone.config", "phone.call_logs", "phone.network_info"} {
		wantErrors[series{id, failed, "_OTHER"}] = 2
		wantAvailability[series{id, failed, ""}] = 1
		wantAvailability[series{id, healthy, ""}] = 1
	}
	wantStates := map[string]string{
		"failed-a": "unreachable", "failed-b": "unreachable", "disabled": "api_disabled",
		"auth-failed": "auth_failed", "unreachable": "unreachable", "healthy": "ok",
	}

	var exported metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &exported); err != nil {
		t.Fatal(err)
	}
	gotErrors, gotAvailability := make(map[series]float64), make(map[series]float64)
	gotStates := make(map[string]string)
	gotWork := make(map[string]float64)
	record := func(metric string, attrs attribute.Set, value float64) {
		name, _ := attrs.Value("io.m7kni.exporter.collector.name")
		tenant, _ := attrs.Value("tenant.id")
		kind, _ := attrs.Value("error.type")
		device, _ := attrs.Value("device.id")
		key := series{name.AsString(), tenant.AsString(), kind.AsString()}
		switch metric {
		case "io.m7kni.exporter.collector.errors":
			if attrs.Len() != 3 {
				t.Errorf("unexpected probe error labels: %v", attrs.ToSlice())
			}
			gotErrors[key] = value
		case "polylens2otel.collector.availability":
			gotAvailability[key] = value
		case semconv.PolyphoneAPIStateName:
			if value == 1 {
				state, _ := attrs.Value("state")
				gotStates[device.AsString()] = state.AsString()
			}
		default:
			if _, ok := wantWork[metric]; ok {
				if device.AsString() != "healthy" || tenant.AsString() != healthy {
					t.Errorf("unexpected %s for %s/%s", metric, tenant.AsString(), device.AsString())
				}
				gotWork[metric] = value
			}
		}
	}
	for _, scope := range exported.ScopeMetrics {
		for _, m := range scope.Metrics {
			switch data := m.Data.(type) {
			case metricdata.Sum[float64]:
				for _, p := range data.DataPoints {
					record(m.Name, p.Attributes, p.Value)
				}
			case metricdata.Gauge[float64]:
				for _, p := range data.DataPoints {
					record(m.Name, p.Attributes, p.Value)
				}
			}
		}
	}
	if !maps.Equal(gotErrors, wantErrors) {
		t.Errorf("probe error series = %v, want %v", gotErrors, wantErrors)
	}
	if !maps.Equal(gotAvailability, wantAvailability) {
		t.Errorf("batch availability = %v, want %v", gotAvailability, wantAvailability)
	}
	if !maps.Equal(gotStates, wantStates) {
		t.Errorf("active API states = %v, want %v", gotStates, wantStates)
	}
	if !maps.Equal(gotWork, wantWork) {
		t.Errorf("healthy phone metrics = %v, want %v", gotWork, wantWork)
	}
}

type phoneProbeAPI struct {
	state phoneclient.State
	err   error
}

func (p phoneProbeAPI) Probe(context.Context) (phoneclient.State, error) { return p.state, p.err }
func (phoneProbeAPI) NetworkStats(context.Context) (phoneclient.NetworkStats, error) {
	return phoneclient.NetworkStats{UpTime: "0 day 0:01:00", RxPackets: "1", TxPackets: "1"}, nil
}
func (phoneProbeAPI) NetworkInfo(context.Context) (phoneclient.NetworkInfo, error) {
	return phoneclient.NetworkInfo{}, nil
}
func (phoneProbeAPI) CallLogs(context.Context) (phoneclient.CallLogs, error) {
	return phoneclient.CallLogs{Placed: []json.RawMessage{json.RawMessage(`{"StartTime":"2026-01-01T00:00:00"}`)}}, nil
}
func (phoneProbeAPI) LineInfo(context.Context) ([]phoneclient.Line, error) {
	return []phoneclient.Line{{LineNumber: "1"}}, nil
}
func (phoneProbeAPI) ConfigGet(context.Context, []string) (map[string]phoneclient.ConfigParam, []string, error) {
	return map[string]phoneclient.ConfigParam{
		"reg.1.address":                 {Source: "config"},
		"tcpIpApp.sntp.olsonTimezoneID": {Value: "UTC"},
	}, nil, nil
}
