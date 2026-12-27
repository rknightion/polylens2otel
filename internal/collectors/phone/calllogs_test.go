package phone

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/polylens2otel/internal/phoneclient"
	"github.com/rknightion/polylens2otel/internal/telemetry"
	"github.com/rknightion/polylens2otel/internal/telemetry/semconv"
	"github.com/rknightion/polylens2otel/internal/telemetrytest"
)

func TestCallLogsEmitRowsPerDevice(t *testing.T) {
	t.Parallel()
	targets := []Target{
		{TenantID: "tenant-a", Device: telemetry.Device{ID: "deskie-id", Name: "deskie"}, API: callLogAPI(loadCallLogsFixture(t, "wave3_deskie_call_logs.json"))},
		{TenantID: "tenant-a", Device: telemetry.Device{ID: "extra-id", Name: "extra"}, API: callLogAPI(loadCallLogsFixture(t, "wave3_extra_call_logs.json"))},
	}
	recorder := telemetrytest.New()

	if err := NewCallLogs(targets).Collect(context.Background(), recorder.Emitter()); err != nil {
		t.Fatalf("collect call logs: %v", err)
	}
	logs := recorder.Logs()
	if got := len(logs); got != 10 {
		t.Fatalf("logs = %d, want 10: %#v", got, logs)
	}
	for _, device := range []string{"deskie", "extra"} {
		count := 0
		for _, log := range logs {
			if log.Attrs[string(semconv.DeviceNameKey)] != device {
				continue
			}
			count++
			if log.Event != semconv.PolyphoneCallRecordEvent {
				t.Errorf("%s event = %q, want %q", device, log.Event, semconv.PolyphoneCallRecordEvent)
			}
			for _, key := range []string{string(semconv.DirectionKey), string(semconv.RemotePartyKey), string(semconv.LineKey), string(semconv.DurationSecondsKey), string(semconv.DispositionKey), string(semconv.StartedAtKey)} {
				if _, ok := log.Attrs[key]; !ok {
					t.Errorf("%s log missing %s: %#v", device, key, log)
				}
			}
		}
		if count != 5 {
			t.Errorf("%s logs = %d, want 5", device, count)
		}
		assertMetric(t, recorder, semconv.PolyphoneCallsName, 5, map[string]string{string(semconv.DeviceNameKey): device, string(semconv.DirectionKey): "placed"})
	}
}

func TestCallLogsEmptyAndUnparseableRowsEmitNothing(t *testing.T) {
	t.Parallel()
	invalidStart := json.RawMessage(`{"LineNumber":"1","StartTime":"not-a-time","RemotePartyName":"ignored","Duration":"15 secs"}`)
	targets := []Target{
		{Device: telemetry.Device{ID: "empty", Name: "empty"}, API: callLogAPI(phoneclient.CallLogs{})},
		{Device: telemetry.Device{ID: "invalid", Name: "invalid"}, API: callLogAPI(phoneclient.CallLogs{Placed: []json.RawMessage{invalidStart}})},
	}
	recorder := telemetrytest.New()

	if err := NewCallLogs(targets).Collect(context.Background(), recorder.Emitter()); err != nil {
		t.Fatalf("collect call logs: %v", err)
	}
	if got := recorder.Logs(); len(got) != 0 {
		t.Fatalf("logs = %#v, want none", got)
	}
	if got := recorder.Metrics(); len(got) != 0 {
		t.Fatalf("metrics = %#v, want none", got)
	}
}

func TestCallLogsCheckpointPreventsRestartReplay(t *testing.T) {
	t.Parallel()
	target := Target{
		TenantID: "tenant-a",
		Device:   telemetry.Device{ID: "deskie-id", Name: "deskie"},
		API:      callLogAPI(loadCallLogsFixture(t, "wave3_deskie_call_logs.json")),
		StateDir: t.TempDir(),
	}
	duplicate := target
	duplicate.API = callLogAPI(loadCallLogsFixture(t, "wave3_deskie_call_logs.json"))
	recorder := telemetrytest.New()
	if err := NewCallLogs([]Target{target, duplicate}).Collect(context.Background(), recorder.Emitter()); err != nil {
		t.Fatalf("first collect call logs: %v", err)
	}
	if got := len(recorder.Logs()); got != 5 {
		t.Fatalf("first logs = %d, want 5 without replay from the duplicate target", got)
	}
	if err := NewCallLogs([]Target{target}).Collect(context.Background(), recorder.Emitter()); err != nil {
		t.Fatalf("second collect call logs: %v", err)
	}
	if got := len(recorder.Logs()); got != 5 {
		t.Fatalf("logs after restart = %d, want 5 without replay", got)
	}
	if got := len(recorder.Metrics()); got != 1 {
		t.Fatalf("metrics after restart = %#v, want first-pass metric only", got)
	}
}

func TestCallLogsMixedSnapshotUsesSavedWatermark(t *testing.T) {
	t.Parallel()
	const (
		placedStart   = "2026-01-15T12:00:00"
		receivedStart = "2026-01-15T11:00:00"
	)
	row := func(start string) json.RawMessage {
		return json.RawMessage(`{"StartTime":"` + start + `"}`)
	}
	previous := row("2026-01-15T10:00:00")
	api := callLogAPI(phoneclient.CallLogs{Placed: []json.RawMessage{previous}})
	target := Target{Device: telemetry.Device{ID: "test-phone"}, API: api, StateDir: t.TempDir()}
	targets := []Target{target}
	collector := NewCallLogs(targets)
	if err := collector.Collect(t.Context(), telemetrytest.New().Emitter()); err != nil {
		t.Fatalf("seed call-log watermark: %v", err)
	}

	placed := row(placedStart)
	api.callLogs = phoneclient.CallLogs{
		Placed:   []json.RawMessage{placed, placed},
		Received: []json.RawMessage{row(receivedStart), previous, row("2026-01-10T09:00:00")},
	}
	recorder := telemetrytest.New()
	if err := collector.Collect(t.Context(), recorder.Emitter()); err != nil {
		t.Fatalf("collect mixed snapshot: %v", err)
	}
	logs := recorder.Logs()
	if len(logs) != 2 {
		t.Fatalf("snapshot emitted %d call records, want 2", len(logs))
	}
	gotRows := make(map[string]string, len(logs))
	for _, log := range logs {
		gotRows[log.Attrs[string(semconv.StartedAtKey)]] = log.Attrs[string(semconv.DirectionKey)]
	}
	wantRows := map[string]string{placedStart: "placed", receivedStart: "received"}
	if !maps.Equal(gotRows, wantRows) {
		t.Fatalf("snapshot rows = %v, want %v", gotRows, wantRows)
	}
	for _, direction := range []string{"placed", "received"} {
		assertMetric(t, recorder, semconv.PolyphoneCallsName, 1, map[string]string{string(semconv.DirectionKey): direction})
	}

	paths, err := filepath.Glob(filepath.Join(target.StateDir, "phone.call_logs", "*.json"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("watermark files = %v, error = %v; want one JSON file", paths, err)
	}
	body, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatalf("read watermark: %v", err)
	}
	var saved struct {
		Version   int      `json:"version"`
		StartTime string   `json:"start_time"`
		Keys      []string `json:"keys"`
	}
	if err := json.Unmarshal(body, &saved); err != nil {
		t.Fatalf("decode watermark: %v", err)
	}
	if saved.Version != 1 || saved.StartTime != placedStart+"Z" || len(saved.Keys) != 1 || saved.Keys[0] != "test-phone\x00"+placedStart {
		t.Fatalf("saved watermark = %s, want version 1 and only the latest placed call", body)
	}

	restart := telemetrytest.New()
	if err := NewCallLogs(targets).Collect(t.Context(), restart.Emitter()); err != nil {
		t.Fatalf("collect after restart: %v", err)
	}
	if len(restart.Logs()) != 0 || len(restart.Metrics()) != 0 {
		t.Fatalf("snapshot replayed after restart: logs %v, metrics %v", restart.Logs(), restart.Metrics())
	}
}

func TestCallLogsEmitLateCompletingRecordOnce(t *testing.T) {
	t.Parallel()
	shortMissed := json.RawMessage(`{"LineNumber":"2","StartTime":"2026-08-13T10:30:00","RemotePartyName":"redacted","Duration":"0 secs"}`)
	longPlaced := json.RawMessage(`{"LineNumber":"1","StartTime":"2026-08-13T10:00:00","RemotePartyName":"redacted","Duration":"2400 secs"}`)
	api := callLogAPI(phoneclient.CallLogs{Missed: []json.RawMessage{shortMissed}})
	target := Target{
		TenantID: "tenant-a",
		Device:   telemetry.Device{ID: "deskie-id", Name: "deskie"},
		API:      api,
		StateDir: t.TempDir(),
	}
	collector := NewCallLogs([]Target{target})

	poll1 := telemetrytest.New()
	if err := collector.Collect(t.Context(), poll1.Emitter()); err != nil {
		t.Fatalf("poll 1 collect call logs: %v", err)
	}
	if got := len(poll1.Logs()); got != 1 {
		t.Fatalf("poll 1 logs = %d, want 1", got)
	}

	api.callLogs = phoneclient.CallLogs{
		Missed: []json.RawMessage{shortMissed},
		Placed: []json.RawMessage{longPlaced},
	}
	poll2 := telemetrytest.New()
	if err := collector.Collect(t.Context(), poll2.Emitter()); err != nil {
		t.Fatalf("poll 2 collect call logs: %v", err)
	}
	if got := len(poll2.Logs()); got != 1 {
		t.Fatalf("poll 2 logs = %d, want 1 late-completing phone call record", got)
	}
	if got := poll2.Logs()[0].Attrs[string(semconv.StartedAtKey)]; got != "2026-08-13T10:00:00" {
		t.Errorf("poll 2 started_at = %q, want 2026-08-13T10:00:00", got)
	}
	assertMetric(t, poll2, semconv.PolyphoneCallsName, 1, map[string]string{string(semconv.DirectionKey): "placed"})

	poll3 := telemetrytest.New()
	if err := NewCallLogs([]Target{target}).Collect(t.Context(), poll3.Emitter()); err != nil {
		t.Fatalf("poll 3 collect call logs: %v", err)
	}
	if len(poll3.Logs()) != 0 || len(poll3.Metrics()) != 0 {
		t.Fatalf("poll 3 replayed records: logs %v, metrics %v", poll3.Logs(), poll3.Metrics())
	}
}

func TestCallLogsPreUpgradeCheckpointDoesNotReplayAndAllowsLaterLateCalls(t *testing.T) {
	t.Parallel()
	stateDir := t.TempDir()
	row := func(start string) json.RawMessage {
		return json.RawMessage(`{"LineNumber":"1","StartTime":"` + start + `","RemotePartyName":"redacted","Duration":"15 secs"}`)
	}
	api := callLogAPI(phoneclient.CallLogs{
		Placed: []json.RawMessage{row("2026-08-13T12:00:00"), row("2026-08-13T11:00:00")},
	})
	target := Target{
		TenantID: "tenant-a",
		Device:   telemetry.Device{ID: "deskie-id", Name: "deskie"},
		API:      api,
		StateDir: stateDir,
	}
	collector := newCallLogs(NewTargetSet([]Target{target}), stateDir, 5*time.Minute)
	path := collector.watermarkPath(target)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("create checkpoint directory: %v", err)
	}
	existing := []byte(`{"version":1,"start_time":"2026-08-13T12:00:00+01:00","keys":["deskie-id\u00002026-08-13T12:00:00"]}`)
	if err := os.WriteFile(path, existing, 0o600); err != nil {
		t.Fatalf("write existing v1 checkpoint: %v", err)
	}

	poll1 := telemetrytest.New()
	if err := collector.Collect(t.Context(), poll1.Emitter()); err != nil {
		t.Fatalf("poll 1 collect call logs: %v", err)
	}
	if got := len(poll1.Logs()); got != 0 {
		t.Fatalf("poll 1 logs = %d, want 0 without replaying pre-upgrade rows", got)
	}

	api.callLogs = phoneclient.CallLogs{
		Placed: []json.RawMessage{row("2026-08-13T12:30:00"), row("2026-08-13T12:00:00"), row("2026-08-13T11:00:00")},
	}
	poll2 := telemetrytest.New()
	if err := collector.Collect(t.Context(), poll2.Emitter()); err != nil {
		t.Fatalf("poll 2 collect call logs: %v", err)
	}
	if got := len(poll2.Logs()); got != 1 || poll2.Logs()[0].Attrs[string(semconv.StartedAtKey)] != "2026-08-13T12:30:00" {
		t.Fatalf("poll 2 logs = %#v, want only 2026-08-13T12:30:00", poll2.Logs())
	}

	api.callLogs = phoneclient.CallLogs{
		Placed:   []json.RawMessage{row("2026-08-13T12:30:00"), row("2026-08-13T12:00:00"), row("2026-08-13T11:00:00")},
		Received: []json.RawMessage{row("2026-08-13T12:15:00")},
	}
	poll3 := telemetrytest.New()
	if err := collector.Collect(t.Context(), poll3.Emitter()); err != nil {
		t.Fatalf("poll 3 collect call logs: %v", err)
	}
	if got := len(poll3.Logs()); got != 1 || poll3.Logs()[0].Attrs[string(semconv.StartedAtKey)] != "2026-08-13T12:15:00" {
		t.Fatalf("poll 3 logs = %#v, want late call 2026-08-13T12:15:00", poll3.Logs())
	}

	poll4 := telemetrytest.New()
	if err := collector.Collect(t.Context(), poll4.Emitter()); err != nil {
		t.Fatalf("poll 4 collect call logs: %v", err)
	}
	if got := len(poll4.Logs()); got != 0 {
		t.Fatalf("poll 4 logs = %d, want 0 without replay", got)
	}
}

func TestCallLogsMigrateLegacyUTCCheckpointToPhoneTimezone(t *testing.T) {
	t.Parallel()
	stateDir := t.TempDir()
	row := json.RawMessage(`{"LineNumber":"1","StartTime":"2026-08-13T11:15:00","RemotePartyName":"redacted","Duration":"15 secs"}`)
	target := Target{
		TenantID: "tenant-a",
		Device:   telemetry.Device{ID: "deskie-id", Name: "deskie"},
		API:      callLogAPI(phoneclient.CallLogs{Placed: []json.RawMessage{row}}),
		StateDir: stateDir,
	}
	collector := newCallLogs(NewTargetSet([]Target{target}), stateDir, 5*time.Minute)
	path := collector.watermarkPath(target)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("create checkpoint directory: %v", err)
	}
	legacy := []byte(`{"start_time":"2026-08-13T10:59:48Z","keys":["deskie-id\\u00002026-08-13T10:59:48"]}`)
	if err := os.WriteFile(path, legacy, 0o600); err != nil {
		t.Fatalf("write legacy checkpoint: %v", err)
	}
	recorder := telemetrytest.New()

	if err := collector.Collect(context.Background(), recorder.Emitter()); err != nil {
		t.Fatalf("collect call logs: %v", err)
	}
	logs := recorder.Logs()
	wantUTC := time.Date(2026, time.August, 13, 10, 15, 0, 0, time.UTC)
	if len(logs) != 1 || !logs[0].Timestamp.Equal(wantUTC) {
		t.Fatalf("logs = %#v; want one call at %s after legacy checkpoint migration", logs, wantUTC)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read migrated checkpoint: %v", err)
	}
	var saved map[string]any
	if err := json.Unmarshal(body, &saved); err != nil {
		t.Fatalf("decode migrated checkpoint: %v", err)
	}
	if saved["version"] != float64(1) {
		t.Fatalf("checkpoint version = %#v; want 1", saved["version"])
	}
	if err := collector.Collect(context.Background(), recorder.Emitter()); err != nil {
		t.Fatalf("collect migrated checkpoint again: %v", err)
	}
	if got := len(recorder.Logs()); got != 1 {
		t.Fatalf("logs after restart = %d; want no replay", got)
	}
}

func TestCallLogsUsePhoneTimezoneAcrossDaylightSaving(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		startTime string
		wantUTC   time.Time
	}{
		{
			name:      "summer",
			startTime: "2026-08-13T10:45:16",
			wantUTC:   time.Date(2026, time.August, 13, 9, 45, 16, 0, time.UTC),
		},
		{
			name:      "winter",
			startTime: "2026-12-13T10:45:16",
			wantUTC:   time.Date(2026, time.December, 13, 10, 45, 16, 0, time.UTC),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			row := json.RawMessage(`{"LineNumber":"1","StartTime":"` + tt.startTime + `","RemotePartyName":"redacted","Duration":"15 secs"}`)
			recorder := telemetrytest.New()
			target := Target{
				Device: telemetry.Device{ID: "deskie", Name: "deskie"},
				API:    callLogAPI(phoneclient.CallLogs{Placed: []json.RawMessage{row}}),
			}

			if err := NewCallLogs([]Target{target}).Collect(context.Background(), recorder.Emitter()); err != nil {
				t.Fatalf("collect call logs: %v", err)
			}
			logs := recorder.Logs()
			if len(logs) != 1 {
				t.Fatalf("logs = %#v; want one call record", logs)
			}
			if !logs[0].Timestamp.Equal(tt.wantUTC) {
				t.Fatalf("timestamp = %s; want %s", logs[0].Timestamp, tt.wantUTC)
			}
		})
	}
}

func TestCallLogsRejectMissingOrInvalidPhoneTimezone(t *testing.T) {
	t.Parallel()
	row := json.RawMessage(`{"LineNumber":"1","StartTime":"2026-08-13T10:45:16","RemotePartyName":"redacted","Duration":"15 secs"}`)
	tests := []struct {
		name        string
		config      map[string]phoneclient.ConfigParam
		invalid     []string
		wantMessage string
	}{
		{
			name:        "missing",
			wantMessage: `missing parameter "tcpIpApp.sntp.olsonTimezoneID"`,
		},
		{
			name: "unsupported",
			config: map[string]phoneclient.ConfigParam{
				"tcpIpApp.sntp.olsonTimezoneID": {Value: "Europe/London"},
			},
			invalid:     []string{"tcpIpApp.sntp.olsonTimezoneID"},
			wantMessage: `unsupported parameter "tcpIpApp.sntp.olsonTimezoneID"`,
		},
		{
			name: "invalid IANA location",
			config: map[string]phoneclient.ConfigParam{
				"tcpIpApp.sntp.olsonTimezoneID": {Value: "Mars/Olympus"},
			},
			wantMessage: `load "Mars/Olympus"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := telemetrytest.New()
			api := &fakeAPI{
				state:         phoneclient.StateOK,
				callLogs:      phoneclient.CallLogs{Placed: []json.RawMessage{row}},
				config:        tt.config,
				invalidParams: tt.invalid,
			}
			target := Target{Device: telemetry.Device{ID: "deskie", Name: "deskie"}, API: api}

			err := NewCallLogs([]Target{target}).Collect(context.Background(), recorder.Emitter())
			if err == nil || !strings.Contains(err.Error(), tt.wantMessage) {
				t.Fatalf("Collect() error = %v; want message containing %q", err, tt.wantMessage)
			}
			if logs := recorder.Logs(); len(logs) != 0 {
				t.Fatalf("logs = %#v; want none for an unresolved phone timezone", logs)
			}
		})
	}
}

type blockingCallLogAPI struct {
	*fakeAPI
	onCallLogs func() error
}

func (a *blockingCallLogAPI) CallLogs(ctx context.Context) (phoneclient.CallLogs, error) {
	if a.onCallLogs != nil {
		if err := a.onCallLogs(); err != nil {
			return phoneclient.CallLogs{}, err
		}
	}
	return a.fakeAPI.CallLogs(ctx)
}

func TestCallLogsCheckpointPersistErrorIncrementsCounter(t *testing.T) {
	t.Parallel()
	stateDir := t.TempDir()
	row := json.RawMessage(`{"LineNumber":"1","StartTime":"2026-08-13T11:15:00","RemotePartyName":"redacted","Duration":"15 secs"}`)
	api := &blockingCallLogAPI{
		fakeAPI: callLogAPI(phoneclient.CallLogs{Placed: []json.RawMessage{row}}),
	}
	target := Target{
		TenantID: "tenant-a",
		Device:   telemetry.Device{ID: "deskie-id", Name: "deskie"},
		API:      api,
		StateDir: stateDir,
	}
	collector := newCallLogs(NewTargetSet([]Target{target}), stateDir, 5*time.Minute)
	watermarkPath := collector.watermarkPath(target)
	api.onCallLogs = func() error {
		// Create a non-empty directory at watermarkPath after loadWatermark succeeds so
		// atomic rename in saveWatermark fails reliably even when tests run as root.
		return os.MkdirAll(filepath.Join(watermarkPath, "blocker"), 0o750)
	}
	recorder := telemetrytest.New()

	err := collector.Collect(context.Background(), recorder.Emitter())
	if err == nil || !strings.Contains(err.Error(), "persist phone deskie-id call-log watermark") {
		t.Fatalf("Collect() error = %v; want watermark persist error", err)
	}

	wantAttrs := map[string]string{
		string(semconv.TenantIDKey):                     "tenant-a",
		string(semconv.IoM7kniExporterCollectorNameKey): callLogsID,
	}
	var persistErrors []telemetrytest.Metric
	for _, m := range recorder.Metrics() {
		if m.Name == semconv.CheckpointPersistErrorsName {
			persistErrors = append(persistErrors, m)
		}
	}
	if len(persistErrors) != 1 || persistErrors[0].Value != 1 || !maps.Equal(persistErrors[0].Attrs, wantAttrs) {
		t.Fatalf("checkpoint persist errors = %#v; want one count=1 metric with attrs %v", persistErrors, wantAttrs)
	}
}

func callLogAPI(logs phoneclient.CallLogs) *fakeAPI {
	return &fakeAPI{
		state:    phoneclient.StateOK,
		callLogs: logs,
		config: map[string]phoneclient.ConfigParam{
			"tcpIpApp.sntp.olsonTimezoneID": {Value: "Europe/London", Source: "config"},
		},
	}
}

func loadCallLogsFixture(t *testing.T, name string) phoneclient.CallLogs {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "..", "phoneclient", "testdata", name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	var envelope struct {
		Data phoneclient.CallLogs `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatalf("decode %s: %v", name, err)
	}
	return envelope.Data
}
