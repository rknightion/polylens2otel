package lens

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	lognoop "go.opentelemetry.io/otel/log/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/rknightion/polylens2otel/internal/collector"
	"github.com/rknightion/polylens2otel/internal/config"
	"github.com/rknightion/polylens2otel/internal/lensclient"
	"github.com/rknightion/polylens2otel/internal/telemetry"
	"github.com/rknightion/polylens2otel/internal/telemetry/semconv"
	"github.com/rknightion/polylens2otel/internal/telemetrytest"
)

func TestRegisterEmitsFixtureDeviceMetrics(t *testing.T) {
	client := fixtureClient(t)
	recorder := telemetrytest.New()
	registry := collector.NewRegistry()
	Register(collector.Deps{
		Config: &config.Config{
			Lens:        config.LensConfig{Tenants: []string{"tenant-a"}},
			Collectors:  config.CollectorConfig{LensDevices: time.Minute},
			Cardinality: config.CardinalityConfig{MaxDevices: 2},
		},
		Registry: registry,
		Services: map[string]any{serviceName: client},
	})

	devices := collectorByID(t, registry, devicesID)
	devices.(*devicesCollector).now = func() time.Time {
		return time.Date(2026, time.August, 12, 9, 19, 59, 71_000_000, time.UTC)
	}
	if err := devices.Collect(context.Background(), recorder.Emitter()); err != nil {
		t.Fatalf("Collect() error = %v", err)
	}

	common := map[string]string{
		string(semconv.TenantIDKey):    "tenant-a",
		string(semconv.DeviceIDKey):    "482567139733",
		string(semconv.DeviceNameKey):  "deskie",
		string(semconv.DeviceMACKey):   "48:25:67:13:97:33",
		string(semconv.DeviceModelKey): "Edge E350",
		string(semconv.SiteNameKey):    "Home",
	}
	if !recorder.HasMetric(semconv.PolylensDeviceConnectedName, common, 1) {
		t.Fatal("missing connected metric for fixture device")
	}
	if !recorder.HasMetric(semconv.PolylensDeviceLastDetectedSecondsName, common, 75.331) {
		t.Fatal("missing last_detected age metric for fixture device")
	}
	if !recorder.HasMetric(semconv.PolylensDeviceLastConfigRequestSecondsName, common, 60) {
		t.Fatal("missing last_config_request age metric for fixture device")
	}
	infoAttrs := copyAttrs(common)
	infoAttrs[string(semconv.VersionKey)] = "8.6.0.1321"
	infoAttrs[string(semconv.BuildKey)] = "1321"
	if !recorder.HasMetric(semconv.PolylensDeviceFirmwareInfoName, infoAttrs, 1) {
		t.Fatal("missing firmware info metric for fixture device")
	}
	for _, metric := range recorder.Metrics() {
		if _, found := metric.Attrs[string(semconv.NetHostIPKey)]; found {
			t.Errorf("device metric %s has unexpected %s attribute", metric.Name, semconv.NetHostIPKey)
		}
	}
}

func TestRegisterEmitsFirmwareCurrentFromFixture(t *testing.T) {
	client := fixtureClient(t)
	recorder := telemetrytest.New()
	registry := registerFixtureCollectors(t, client, 2)

	if err := collectorByID(t, registry, firmwareID).Collect(context.Background(), recorder.Emitter()); err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	if !recorder.HasMetric(semconv.PolylensDeviceFirmwareCurrentName, map[string]string{
		string(semconv.TenantIDKey): "tenant-a",
		string(semconv.DeviceIDKey): "482567139733",
	}, 1) {
		t.Fatal("missing current firmware metric for matching fixture version")
	}
}

func TestActiveCallsCollectorEmitsStateCount(t *testing.T) {
	client := fixtureClient(t)
	client.calls["482567139733"] = []lensclient.Call{{ID: "call-a", State: "connected"}, {ID: "call-b", State: "connected"}}
	recorder := telemetrytest.New()
	registry := registerFixtureCollectors(t, client, 2)

	if err := collectorByID(t, registry, activeCallsID).Collect(context.Background(), recorder.Emitter()); err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	if !recorder.HasMetric(semconv.PolylensDeviceActiveCallsName, map[string]string{
		string(semconv.TenantIDKey): "tenant-a",
		string(semconv.DeviceIDKey): "482567139733",
		string(semconv.StateKey):    "connected",
	}, 2) {
		t.Fatal("missing active-call count by state")
	}
}

func TestActiveCallsCollectorDoesNotInventStateForEmptyFixture(t *testing.T) {
	client := fixtureClient(t)
	recorder := telemetrytest.New()
	registry := registerFixtureCollectors(t, client, 2)

	if err := collectorByID(t, registry, activeCallsID).Collect(context.Background(), recorder.Emitter()); err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	for _, metric := range recorder.Metrics() {
		if metric.Name == semconv.PolylensDeviceActiveCallsName {
			t.Fatalf("empty active-calls fixture emitted %#v", metric)
		}
	}
}

func TestActiveCallsCollectorZerosClearedCallState(t *testing.T) {
	client := fixtureClient(t)
	registry := registerFixtureCollectors(t, client, 2)
	activeCalls := collectorByID(t, registry, activeCallsID)

	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() {
		if err := provider.Shutdown(context.Background()); err != nil {
			t.Errorf("shutdown meter provider: %v", err)
		}
	})
	emitter := telemetry.NewEmitter(
		provider.Meter("test"),
		lognoop.NewLoggerProvider().Logger("test"),
		tracenoop.NewTracerProvider().Tracer("test"),
	)

	readActiveCalls := func(deviceID string) map[string]float64 {
		t.Helper()
		var collected metricdata.ResourceMetrics
		if err := reader.Collect(t.Context(), &collected); err != nil {
			t.Fatalf("collect metrics: %v", err)
		}
		values := make(map[string]float64)
		for _, scope := range collected.ScopeMetrics {
			for _, m := range scope.Metrics {
				if m.Name != semconv.PolylensDeviceActiveCallsName {
					continue
				}
				gauge, ok := m.Data.(metricdata.Gauge[float64])
				if !ok {
					t.Fatalf("metric %q data = %T, want gauge", m.Name, m.Data)
				}
				for _, pt := range gauge.DataPoints {
					dev, _ := pt.Attributes.Value(semconv.DeviceIDKey)
					if dev.AsString() != deviceID {
						continue
					}
					state, _ := pt.Attributes.Value(semconv.StateKey)
					values[state.AsString()] = pt.Value
				}
			}
		}
		return values
	}

	client.calls["482567139733"] = []lensclient.Call{{ID: "call-a", State: "connected"}, {ID: "call-b", State: "connected"}}
	if err := activeCalls.Collect(t.Context(), emitter); err != nil {
		t.Fatalf("poll 1 Collect() error = %v", err)
	}
	if got := readActiveCalls("482567139733"); !maps.Equal(got, map[string]float64{"connected": 2}) {
		t.Fatalf("poll 1 active_calls = %v, want map[connected:2]", got)
	}

	client.calls["482567139733"] = nil
	if err := activeCalls.Collect(t.Context(), emitter); err != nil {
		t.Fatalf("poll 2 Collect() error = %v", err)
	}
	if got := readActiveCalls("482567139733"); got["connected"] != 0 {
		t.Fatalf("poll 2 active_calls = %v, want connected cleared to 0", got)
	}

	client.calls["482567139733"] = []lensclient.Call{{ID: "call-c", State: "ringing"}}
	if err := activeCalls.Collect(t.Context(), emitter); err != nil {
		t.Fatalf("poll 3 Collect() error = %v", err)
	}
	if got := readActiveCalls("482567139733"); got["ringing"] != 1 || got["connected"] != 0 {
		t.Fatalf("poll 3 active_calls = %v, want ringing=1 connected=0", got)
	}

	client.calls["482567139733"] = []lensclient.Call{{ID: "call-c", State: "connected"}}
	if err := activeCalls.Collect(t.Context(), emitter); err != nil {
		t.Fatalf("poll 4 Collect() error = %v", err)
	}
	if got := readActiveCalls("482567139733"); got["ringing"] != 0 || got["connected"] != 1 {
		t.Fatalf("poll 4 active_calls = %v, want ringing=0 connected=1", got)
	}
}

func TestActiveCallsCollectorZerosDisappearedDevice(t *testing.T) {
	client := fixtureClient(t)
	registry := registerFixtureCollectors(t, client, 2)
	activeCalls := collectorByID(t, registry, activeCallsID)
	recorder := telemetrytest.New()

	client.calls["482567139733"] = []lensclient.Call{{ID: "call-a", State: "connected"}}
	if err := activeCalls.Collect(t.Context(), recorder.Emitter()); err != nil {
		t.Fatalf("poll 1 Collect() error = %v", err)
	}

	client.devices = client.devices[1:]
	if err := activeCalls.Collect(t.Context(), recorder.Emitter()); err != nil {
		t.Fatalf("poll 2 Collect() error = %v", err)
	}
	if !recorder.HasMetric(semconv.PolylensDeviceActiveCallsName, map[string]string{
		string(semconv.TenantIDKey): "tenant-a",
		string(semconv.DeviceIDKey): "482567139733",
		string(semconv.StateKey):    "connected",
	}, 0) {
		t.Fatalf("missing zeroed active_calls metric for disappeared device: %+v", recorder.Metrics())
	}
}

func TestDevicesCollectorDropsInvalidEventTimestamp(t *testing.T) {
	client := fixtureClient(t)
	client.devices[0].LastDetected = "not-a-timestamp"
	recorder := telemetrytest.New()
	registry := registerFixtureCollectors(t, client, 2)
	devices := collectorByID(t, registry, devicesID).(*devicesCollector)
	devices.now = func() time.Time { return time.Date(2026, time.August, 12, 9, 20, 0, 0, time.UTC) }

	if err := devices.Collect(context.Background(), recorder.Emitter()); err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	for _, metric := range recorder.Metrics() {
		if metric.Name == semconv.PolylensDeviceLastDetectedSecondsName && metric.Attrs[string(semconv.DeviceIDKey)] == "482567139733" {
			t.Fatalf("invalid timestamp emitted %#v", metric)
		}
	}
}

func TestRegisterUsesFrozenLensCollectors(t *testing.T) {
	cfg := config.Default()
	registry := collector.NewRegistry()
	Register(collector.Deps{Config: &cfg, Registry: registry, Services: map[string]any{serviceName: fixtureClient(t)}})

	want := map[string]time.Duration{
		devicesID:     time.Minute,
		activeCallsID: time.Minute,
		firmwareID:    24 * time.Hour,
	}
	for _, entry := range registry.Entries() {
		interval, ok := want[entry.ID()]
		if !ok {
			t.Fatalf("unexpected collector ID %q", entry.ID())
		}
		if entry.Interval() != interval {
			t.Errorf("%s interval = %s; want %s", entry.ID(), entry.Interval(), interval)
		}
		delete(want, entry.ID())
	}
	if len(want) != 0 {
		t.Fatalf("missing collectors: %#v", want)
	}
}

func TestRegisterSkipsLensCollectorsWhenClientIsUnavailable(t *testing.T) {
	registry := collector.NewRegistry()
	Register(collector.Deps{Config: &config.Config{}, Registry: registry})
	if got := len(registry.Entries()); got != 0 {
		t.Fatalf("registered collectors = %d, want 0 without Lens client", got)
	}
}

func TestDevicesCollectorRejectsDeviceCountOverMax(t *testing.T) {
	client := fixtureClient(t)
	recorder := telemetrytest.New()
	registry := registerFixtureCollectors(t, client, 1)

	if err := collectorByID(t, registry, devicesID).Collect(context.Background(), recorder.Emitter()); err == nil {
		t.Fatal("Collect() error = nil, want cardinality guard failure")
	}
	if !recorder.HasMetric(semconv.APIUnexpectedName, map[string]string{string(semconv.SourceKey): "lens"}, 1) {
		t.Fatal("missing api.unexpected metric for cardinality guard failure")
	}
}

func TestDevicesCollectorNormalizesDiscoveredTenants(t *testing.T) {
	client := &discoveringLens{fixtureLens: fixtureClient(t), tenants: []lensclient.Tenant{
		{ID: " tenant-b "}, {ID: "tenant-b"}, {ID: "  "}, {ID: ""}, {ID: "tenant-a\n"}, {ID: "tenant-a"},
	}}
	recorder := telemetrytest.New()
	registry := collector.NewRegistry()
	Register(collector.Deps{
		Config: &config.Config{
			Collectors:  config.CollectorConfig{LensDevices: time.Minute},
			Cardinality: config.CardinalityConfig{MaxDevices: 100},
		},
		Registry: registry,
		Services: map[string]any{serviceName: client},
	})

	if err := collectorByID(t, registry, devicesID).Collect(context.Background(), recorder.Emitter()); err != nil {
		t.Fatalf("Collect() error = %v", err)
	}

	if want := []string{"tenant-b", "tenant-a"}; !slices.Equal(client.queried, want) {
		t.Fatalf("Devices() tenants = %q, want %q", client.queried, want)
	}
	stamped := make(map[string]bool)
	for _, metric := range recorder.Metrics() {
		if metric.Name == semconv.PolylensDeviceConnectedName {
			stamped[metric.Attrs[string(semconv.TenantIDKey)]] = true
		}
	}
	if want := map[string]bool{"tenant-b": true, "tenant-a": true}; !maps.Equal(stamped, want) {
		t.Fatalf("stamped tenants = %v, want %v", stamped, want)
	}
}

type discoveringLens struct {
	*fixtureLens
	tenants []lensclient.Tenant
	queried []string
}

func (c *discoveringLens) Tenants(context.Context) ([]lensclient.Tenant, error) {
	return c.tenants, nil
}

func (c *discoveringLens) Devices(ctx context.Context, tenantID string) ([]lensclient.Device, error) {
	c.queried = append(c.queried, tenantID)
	return c.fixtureLens.Devices(ctx, tenantID)
}

func registerFixtureCollectors(t *testing.T, client *fixtureLens, maxDevices int) *collector.Registry {
	t.Helper()
	registry := collector.NewRegistry()
	Register(collector.Deps{
		Config: &config.Config{
			Lens:        config.LensConfig{Tenants: []string{"tenant-a"}},
			Collectors:  config.CollectorConfig{LensDevices: time.Minute, LensActiveCalls: time.Minute, LensFirmware: 24 * time.Hour},
			Cardinality: config.CardinalityConfig{MaxDevices: maxDevices},
		},
		Registry: registry,
		Services: map[string]any{serviceName: client},
	})
	return registry
}

func collectorByID(t *testing.T, registry *collector.Registry, id string) collector.Collector {
	t.Helper()
	for _, entry := range registry.Entries() {
		if entry.ID() == id {
			return entry
		}
	}
	t.Fatalf("collector %q not registered", id)
	return nil
}

type fixtureLens struct {
	devices  []lensclient.Device
	calls    map[string][]lensclient.Call
	firmware lensclient.Firmware
}

func (c *fixtureLens) Devices(context.Context, string) ([]lensclient.Device, error) {
	return c.devices, nil
}
func (c *fixtureLens) ActiveCalls(_ context.Context, deviceID string) ([]lensclient.Call, error) {
	return c.calls[deviceID], nil
}
func (c *fixtureLens) LatestFirmware(context.Context, string) (lensclient.Firmware, error) {
	return c.firmware, nil
}

func fixtureClient(t *testing.T) *fixtureLens {
	t.Helper()
	var devicesResponse struct {
		Data struct {
			Tenant struct {
				Inventory struct {
					DeviceSearch struct {
						Edges []struct {
							Node lensclient.Device `json:"node"`
						} `json:"edges"`
					} `json:"deviceSearch"`
				} `json:"inventory"`
			} `json:"tenant"`
		} `json:"data"`
	}
	decodeFixture(t, "devicesearch.json", &devicesResponse)
	var firmwareResponse struct {
		Data struct {
			Firmware lensclient.Firmware `json:"availableProductSoftwareByPid"`
		} `json:"data"`
	}
	decodeFixture(t, "firmware.json", &firmwareResponse)
	var activeCallsResponse struct {
		Data struct {
			ActiveCalls struct {
				Calls []lensclient.Call `json:"calls"`
			} `json:"activeCalls"`
		} `json:"data"`
	}
	decodeFixture(t, "activecalls.json", &activeCallsResponse)

	devices := make([]lensclient.Device, 0, len(devicesResponse.Data.Tenant.Inventory.DeviceSearch.Edges))
	for _, edge := range devicesResponse.Data.Tenant.Inventory.DeviceSearch.Edges {
		devices = append(devices, edge.Node)
	}
	calls := make(map[string][]lensclient.Call, len(devices))
	if len(devices) > 0 {
		calls[devices[0].ID] = activeCallsResponse.Data.ActiveCalls.Calls
	}
	return &fixtureLens{devices: devices, calls: calls, firmware: firmwareResponse.Data.Firmware}
}

func decodeFixture(t *testing.T, name string, out any) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "lensclient", "testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	if err := json.Unmarshal(data, out); err != nil {
		t.Fatalf("decode fixture %s: %v", name, err)
	}
}

func copyAttrs(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}
