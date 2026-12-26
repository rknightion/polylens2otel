package phone

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/rknightion/polylens2otel/internal/phoneclient"
	"github.com/rknightion/polylens2otel/internal/telemetry"
	"github.com/rknightion/polylens2otel/internal/telemetrytest"
)

func TestCollectorCheckpointBytes(t *testing.T) {
	t.Parallel()
	stateDir := t.TempDir()
	target := Target{
		TenantID: "tenant-a",
		Device:   telemetry.Device{ID: "device-a"},
		API: callLogAPI(phoneclient.CallLogs{Placed: []json.RawMessage{
			json.RawMessage(`{"StartTime":"2026-08-13T12:00:00"}`),
			json.RawMessage(`{"StartTime":"2026-08-13T11:00:00"}`),
		}}),
		StateDir: stateDir,
	}
	if err := NewCallLogs([]Target{target}).Collect(t.Context(), telemetrytest.New().Emitter()); err != nil {
		t.Fatal(err)
	}
	paths, err := filepath.Glob(filepath.Join(stateDir, "phone.call_logs", "*.json"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("checkpoint files = %v, error = %v; want one JSON file", paths, err)
	}
	body, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"version":1,"start_time":"2026-08-13T12:00:00+01:00","keys":["device-a\u00002026-08-13T12:00:00"],"floor":"2026-08-10T12:00:00+01:00","seen":[{"key":"device-a\u00002026-08-13T11:00:00","start_time":"2026-08-13T11:00:00+01:00"},{"key":"device-a\u00002026-08-13T12:00:00","start_time":"2026-08-13T12:00:00+01:00"}]}`
	if string(body) != want {
		t.Errorf("checkpoint bytes = %q, want %q", body, want)
	}
}
