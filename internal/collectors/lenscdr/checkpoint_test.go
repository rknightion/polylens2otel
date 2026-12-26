package lenscdr

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/rknightion/polylens2otel/internal/telemetrytest"
)

func TestCollectorCheckpointBytes(t *testing.T) {
	t.Parallel()
	page := json.RawMessage(`{"meetingRecordLists":{"edges":[
		{"node":{"deviceId":"device-a","startTime":"2026-01-15T12:00:00.123Z","endTime":"2026-01-15T12:00:01Z"}},
		{"node":{"deviceId":"device-b","startTime":"2026-01-15T12:00:00.123Z","endTime":"2026-01-15T12:00:01Z"}},
		{"node":{"deviceId":"older-device","startTime":"2026-01-15T11:00:00Z","endTime":"2026-01-15T11:00:01Z"}}
	]}}`)
	stateDir := t.TempDir()
	c := New(&fakeQuery{responses: []json.RawMessage{page}}, stateDir, "tenant-a")
	if err := c.Collect(t.Context(), telemetrytest.New().Emitter()); err != nil {
		t.Fatal(err)
	}
	paths, err := filepath.Glob(filepath.Join(stateDir, "lens.cdr", "*.json"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("checkpoint files = %v, error = %v; want one JSON file", paths, err)
	}
	body, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"start_time":"2026-01-15T12:00:00.123Z","keys":["device-a\u00002026-01-15T12:00:00.123Z","device-b\u00002026-01-15T12:00:00.123Z"]}`
	if string(body) != want {
		t.Errorf("checkpoint bytes = %q, want %q", body, want)
	}
}
