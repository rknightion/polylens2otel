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
	const want = `{"start_time":"2026-01-15T12:00:00.123Z","keys":["device-a\u00002026-01-15T12:00:00.123Z","device-b\u00002026-01-15T12:00:00.123Z"],"floor":"2026-01-12T12:00:00.123Z","seen":[{"key":"older-device\u00002026-01-15T11:00:00Z","start_time":"2026-01-15T11:00:00Z"},{"key":"device-a\u00002026-01-15T12:00:00.123Z","start_time":"2026-01-15T12:00:00.123Z"},{"key":"device-b\u00002026-01-15T12:00:00.123Z","start_time":"2026-01-15T12:00:00.123Z"}]}`
	if string(body) != want {
		t.Errorf("checkpoint bytes = %q, want %q", body, want)
	}
}

func TestCollectorCheckpointPrunesRowsOutsideLookbackWindow(t *testing.T) {
	t.Parallel()
	page := json.RawMessage(`{"meetingRecordLists":{"edges":[
		{"node":{"deviceId":"expired-device","startTime":"2026-01-10T12:00:00Z","endTime":"2026-01-10T12:05:00Z"}},
		{"node":{"deviceId":"recent-device","startTime":"2026-01-15T12:00:00Z","endTime":"2026-01-15T12:05:00Z"}}
	]}}`)
	stateDir := t.TempDir()
	if err := New(&fakeQuery{responses: []json.RawMessage{page}}, stateDir, "tenant-a").Collect(t.Context(), telemetrytest.New().Emitter()); err != nil {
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
	var saved struct {
		Floor string            `json:"floor"`
		Seen  []json.RawMessage `json:"seen"`
	}
	if err := json.Unmarshal(body, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Seen) != 1 {
		t.Fatalf("saved seen entries = %d, want 1 after pruning expired row: %s", len(saved.Seen), body)
	}
	replay := telemetrytest.New()
	if err := New(&fakeQuery{responses: []json.RawMessage{page}}, stateDir, "tenant-a").Collect(t.Context(), replay.Emitter()); err != nil {
		t.Fatal(err)
	}
	if got := len(replay.Logs()); got != 0 {
		t.Fatalf("replay logs = %d, want 0 even for pruned expired row", got)
	}
}
