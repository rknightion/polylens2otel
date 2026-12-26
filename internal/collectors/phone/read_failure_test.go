package phone

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/polylens2otel/internal/collector"
	"github.com/rknightion/polylens2otel/internal/config"
	"github.com/rknightion/polylens2otel/internal/phoneclient"
	"github.com/rknightion/polylens2otel/internal/telemetry"
	"github.com/rknightion/polylens2otel/internal/telemetry/semconv"
	"github.com/rknightion/polylens2otel/internal/telemetrytest"
)

type pollingAPI struct {
	*fakeAPI
	readErr, timezoneErr error
	probes               int
}

func (a *pollingAPI) Probe(ctx context.Context) (phoneclient.State, error) {
	a.probes++
	return a.fakeAPI.Probe(ctx)
}
func (a *pollingAPI) NetworkStats(context.Context) (phoneclient.NetworkStats, error) {
	return a.networkStats, a.readErr
}
func (a *pollingAPI) NetworkInfo(context.Context) (phoneclient.NetworkInfo, error) {
	return a.networkInfo, a.readErr
}
func (a *pollingAPI) LineInfo(context.Context) ([]phoneclient.Line, error) {
	return a.lines, a.readErr
}
func (a *pollingAPI) CallLogs(context.Context) (phoneclient.CallLogs, error) {
	return a.callLogs, a.readErr
}
func (a *pollingAPI) ConfigGet(_ context.Context, params []string) (map[string]phoneclient.ConfigParam, []string, error) {
	if len(params) == 1 && params[0] == phoneTimezoneParam {
		return a.config, nil, a.timezoneErr
	}
	return a.config, nil, a.readErr
}

func pollingPhone() *pollingAPI {
	api := callLogAPI(phoneclient.CallLogs{Placed: []json.RawMessage{json.RawMessage(`{"StartTime":"2025-01-01T12:00:00"}`)}})
	api.networkStats = phoneclient.NetworkStats{UpTime: "0 day 0:01:00", RxPackets: "7", TxPackets: "4"}
	api.lines = []phoneclient.Line{{LineNumber: "1"}}
	api.config["feature.example.enabled"] = phoneclient.ConfigParam{Source: "config"}
	return &pollingAPI{fakeAPI: api}
}

func pollingCollectors(dir string, a, b API) []collector.Collector {
	cfg := config.Default()
	cfg.Phone.ConfigParams = []string{"feature.example.enabled"}
	registry := collector.NewRegistry()
	Register(collector.Deps{Config: &cfg, Registry: registry, Services: map[string]any{ServiceTargets: []Target{
		{Device: telemetry.Device{ID: "first", Name: "first"}, StateDir: dir, API: a},
		{Device: telemetry.Device{ID: "second", Name: "second"}, StateDir: dir, API: b},
	}}})
	return registry.Entries()
}

func TestPhoneReadIsolation(t *testing.T) {
	t.Parallel()
	metrics := map[string]string{StatusID: semconv.PolyphoneNetworkPacketsName, LinesID: semconv.PolyphoneLinesTotalName,
		ConfigID: semconv.PolyphoneConfigParamSourceName, NetworkInfoID: semconv.PolyphoneNetworkInfoName, callLogsID: semconv.PolyphoneCallsName}
	for _, failed := range []string{"first", "second"} {
		a, b := pollingPhone(), pollingPhone()
		bad, healthy := a, "second"
		if failed == "second" {
			bad, healthy = b, "first"
		}
		dir := t.TempDir()
		for _, c := range pollingCollectors(dir, a, b) {
			t.Run(failed+"/"+c.ID(), func(t *testing.T) {
				bad.readErr = errors.New("private read details")
				r := telemetrytest.New()
				err := c.Collect(t.Context(), r.Emitter())
				if !errors.Is(err, bad.readErr) || strings.Contains(err.Error(), bad.readErr.Error()) {
					t.Errorf("expected wrapped, redacted read error, got %v", err)
				}
				bad.readErr = nil
				want := 1.0
				if c.ID() == StatusID {
					want = 7
				}
				device := string(semconv.DeviceNameKey)
				assertMetric(t, r, metrics[c.ID()], want, map[string]string{device: healthy})
				r = telemetrytest.New()
				if err := c.Collect(t.Context(), r.Emitter()); err != nil {
					t.Fatal(err)
				}
				assertMetric(t, r, metrics[c.ID()], want, map[string]string{device: failed})
				if c.ID() == StatusID {
					assertMetric(t, r, metrics[c.ID()], 0, map[string]string{device: healthy})
				}
				if logs := r.Logs(); c.ID() == callLogsID && (len(logs) != 1 || logs[0].Attrs[device] != failed) {
					t.Fatalf("retry should emit only recovered phone: %v", logs)
				}
			})
		}
	}
}

func TestPhoneRefreshPreservesCollectorState(t *testing.T) {
	t.Parallel()
	a, b := pollingPhone(), pollingPhone()
	b.networkStats.RxPackets = "12"
	b.callLogs.Placed = append(b.callLogs.Placed, json.RawMessage(`{"StartTime":"2025-01-01T13:00:00"}`))
	target := Target{TenantID: "tenant", Device: telemetry.Device{ID: "handset", IP: "old.example"}, API: a}
	targets := NewTargetSet([]Target{target})
	cfg := &config.Config{
		Phone:      config.PhoneConfig{Enabled: true},
		Collectors: config.CollectorConfig{PhoneStatus: time.Second, PhoneCallLogs: time.Second},
	}
	cfg.State.Dir = t.TempDir()
	registry := collector.NewRegistry()
	Register(collector.Deps{Config: cfg, Registry: registry, Services: map[string]any{ServiceTargets: targets}})
	poll := func() *telemetrytest.Recorder {
		t.Helper()
		r := telemetrytest.New()
		for _, c := range registry.Entries() {
			if c.ID() == StatusID || c.ID() == callLogsID {
				if err := c.Collect(t.Context(), r.Emitter()); err != nil {
					t.Fatal(err)
				}
			}
		}
		return r
	}
	attrs := map[string]string{string(semconv.DeviceIDKey): "handset", string(semconv.DirectionKey): "rx"}
	assertMetric(t, poll(), semconv.PolyphoneNetworkPacketsName, 7, attrs)
	target.API, target.Device.IP = b, "new.example"
	targets.Replace([]Target{target})
	r := poll()
	assertMetric(t, r, semconv.PolyphoneNetworkPacketsName, 5, attrs)
	if logs := r.Logs(); len(logs) != 1 || logs[0].Attrs[string(semconv.StartedAtKey)] != "2025-01-01T13:00:00" {
		t.Fatalf("address change should emit only new call records: %v", logs)
	}
}

func TestPhoneReadFailuresAndCancellation(t *testing.T) {
	t.Parallel()
	a, b := pollingPhone(), pollingPhone()
	a.readErr, b.readErr = errors.New("one"), errors.New("two")
	a.timezoneErr = errors.New("timezone")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, c := range pollingCollectors(t.TempDir(), a, b) {
		want := a.readErr
		if c.ID() == callLogsID {
			want = a.timezoneErr
		}
		if err := c.Collect(t.Context(), telemetrytest.New().Emitter()); !errors.Is(err, want) || !errors.Is(err, b.readErr) {
			t.Errorf("%s: missing read failure: %v", c.ID(), err)
		}
		a.probes, b.probes = 0, 0
		if err := c.Collect(ctx, telemetrytest.New().Emitter()); !errors.Is(err, context.Canceled) || a.probes+b.probes != 0 {
			t.Errorf("%s: cancelled poll made %d probes, returned %v", c.ID(), a.probes+b.probes, err)
		}
	}
}
