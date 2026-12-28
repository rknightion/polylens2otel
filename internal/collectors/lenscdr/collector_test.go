package lenscdr

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/polylens2otel/internal/collector"
	"github.com/rknightion/polylens2otel/internal/config"
	"github.com/rknightion/polylens2otel/internal/telemetry/semconv"
	"github.com/rknightion/polylens2otel/internal/telemetrytest"
)

func TestCollectParsesFixtureComputesDurationAndDeduplicates(t *testing.T) {
	fixture := readFixture(t)
	first := fixturePage(t, fixture, true, "second")
	second := fixturePage(t, fixture, false, "") // Deliberately repeats the same CDR rows.
	recorder := telemetrytest.New()
	c := New(&fakeQuery{responses: []json.RawMessage{first, second}}, filepath.Join(t.TempDir(), "state"), "tenant-a")

	if err := c.Collect(context.Background(), recorder.Emitter()); err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	logs := recorder.Logs()
	if len(logs) != 2 {
		t.Fatalf("emitted logs = %d, want 2 after page dedupe", len(logs))
	}
	if logs[0].Event != semconv.PolylensCDREvent {
		t.Errorf("event = %q, want %q", logs[0].Event, semconv.PolylensCDREvent)
	}
	if got := logs[0].Attrs[string(semconv.DurationSecondsKey)]; got != "9" {
		t.Errorf("duration_seconds = %q, want 9", got)
	}
	if got := logs[1].Attrs[string(semconv.DurationSecondsKey)]; got != "16" {
		t.Errorf("duration_seconds = %q, want 16", got)
	}
	if got := logs[0].Attrs[string(semconv.DeviceIDKey)]; got != "482567139733" {
		t.Errorf("device.id = %q, want fixture device ID", got)
	}
	for _, log := range logs {
		if got := log.Attrs[string(semconv.NetHostIPKey)]; got != "192.0.2.139" {
			t.Errorf("net.host.ip = %q, want fixture device address", got)
		}
	}
}

func TestCollectWatermarkSurvivesRestart(t *testing.T) {
	fixture := readFixture(t)
	page := fixturePage(t, fixture, false, "")
	stateDir := filepath.Join(t.TempDir(), "state")

	first := telemetrytest.New()
	if err := New(&fakeQuery{responses: []json.RawMessage{page}}, stateDir, "tenant-a").Collect(context.Background(), first.Emitter()); err != nil {
		t.Fatalf("first Collect() error = %v", err)
	}
	if got := len(first.Logs()); got != 2 {
		t.Fatalf("first emitted logs = %d, want 2", got)
	}

	second := telemetrytest.New()
	if err := New(&fakeQuery{responses: []json.RawMessage{page}}, stateDir, "tenant-a").Collect(context.Background(), second.Emitter()); err != nil {
		t.Fatalf("second Collect() error = %v", err)
	}
	if got := len(second.Logs()); got != 0 {
		t.Errorf("logs after restart = %d, want 0 because watermark was persisted", got)
	}
}

// The watermark file is the only state this exporter persists for Lens CDRs. The path and content
// below are written by hand as an earlier release left them, so an upgrade must not replay calls.
func TestCollectReadsWatermarkWrittenBeforeUpgrade(t *testing.T) {
	page := fixturePage(t, readFixture(t), false, "")
	first := telemetrytest.New()
	if err := New(&fakeQuery{responses: []json.RawMessage{page}}, t.TempDir(), "tenant-a").Collect(context.Background(), first.Emitter()); err != nil {
		t.Fatalf("first Collect() error = %v", err)
	}
	newest := first.Logs()[0].Timestamp
	var keys []string
	for _, l := range first.Logs() {
		if l.Timestamp.After(newest) {
			newest = l.Timestamp
		}
	}
	for _, l := range first.Logs() {
		if l.Timestamp.Equal(newest) {
			var row struct{ DeviceID, StartTime string }
			if err := json.Unmarshal([]byte(l.Body), &row); err != nil {
				t.Fatal(err)
			}
			keys = append(keys, row.DeviceID+"\x00"+row.StartTime)
		}
	}
	body, err := json.Marshal(map[string]any{"start_time": newest.Format(time.RFC3339Nano), "keys": keys})
	if err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	sum := sha256.Sum256([]byte("tenant-a"))
	path := filepath.Join(stateDir, "lens.cdr", hex.EncodeToString(sum[:])+".json")
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}

	upgraded := telemetrytest.New()
	if err := New(&fakeQuery{responses: []json.RawMessage{page}}, stateDir, "tenant-a").Collect(context.Background(), upgraded.Emitter()); err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	if got := len(upgraded.Logs()); got != 0 {
		t.Errorf("logs after upgrade = %d, want 0", got)
	}
}

func TestCollectEmitsLateCompletingCDROnce(t *testing.T) {
	t.Parallel()
	shortCall := `{"node":{"deviceId":"device-b","mac":"482567908b97","startTime":"2026-01-15T10:05:00Z","endTime":"2026-01-15T10:10:00Z","callDirection":"OUTGOING","hardwareModel":"Edge E350"}}`
	longCall := `{"node":{"deviceId":"device-a","mac":"482567139733","startTime":"2026-01-15T10:00:00Z","endTime":"2026-01-15T10:30:00Z","callDirection":"INCOMING","hardwareModel":"Edge E350"}}`
	poll1Page := json.RawMessage(`{"meetingRecordLists":{"pageInfo":{"hasNextPage":false},"edges":[` + shortCall + `]}}`)
	poll2Page := json.RawMessage(`{"meetingRecordLists":{"pageInfo":{"hasNextPage":false},"edges":[` + shortCall + `,` + longCall + `]}}`)
	stateDir := filepath.Join(t.TempDir(), "state")

	poll1 := telemetrytest.New()
	if err := New(&fakeQuery{responses: []json.RawMessage{poll1Page}}, stateDir, "tenant-a").Collect(t.Context(), poll1.Emitter()); err != nil {
		t.Fatalf("poll 1 Collect() error = %v", err)
	}
	if got := len(poll1.Logs()); got != 1 {
		t.Fatalf("poll 1 logs = %d, want 1", got)
	}

	poll2 := telemetrytest.New()
	if err := New(&fakeQuery{responses: []json.RawMessage{poll2Page}}, stateDir, "tenant-a").Collect(t.Context(), poll2.Emitter()); err != nil {
		t.Fatalf("poll 2 Collect() error = %v", err)
	}
	if got := len(poll2.Logs()); got != 1 {
		t.Fatalf("poll 2 logs = %d, want 1 late-completing CDR", got)
	}
	if got := poll2.Logs()[0].Attrs[string(semconv.DeviceIDKey)]; got != "device-a" {
		t.Errorf("poll 2 device.id = %q, want device-a", got)
	}

	poll3 := telemetrytest.New()
	if err := New(&fakeQuery{responses: []json.RawMessage{poll2Page}}, stateDir, "tenant-a").Collect(t.Context(), poll3.Emitter()); err != nil {
		t.Fatalf("poll 3 Collect() error = %v", err)
	}
	if got := len(poll3.Logs()); got != 0 {
		t.Errorf("poll 3 logs = %d, want 0 without replay", got)
	}
}

func TestCollectEmitsAllValidRowsWhenPageIsNewestFirst(t *testing.T) {
	fixture := readFixture(t)
	page := fixturePage(t, fixture, false, "")
	var response map[string]any
	if err := json.Unmarshal(page, &response); err != nil {
		t.Fatalf("decode fixture page: %v", err)
	}
	edges := response["meetingRecordLists"].(map[string]any)["edges"].([]any)
	edges[0], edges[1] = edges[1], edges[0]
	page, err := json.Marshal(response)
	if err != nil {
		t.Fatalf("encode newest-first fixture page: %v", err)
	}

	recorder := telemetrytest.New()
	c := New(&fakeQuery{responses: []json.RawMessage{page}}, filepath.Join(t.TempDir(), "state"), "tenant-a")
	if err := c.Collect(context.Background(), recorder.Emitter()); err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	if got := len(recorder.Logs()); got != 2 {
		t.Errorf("emitted logs = %d, want 2 for a newest-first page", got)
	}
}

func TestCollectDropsRowWithInvalidTimestamp(t *testing.T) {
	fixture := readFixture(t)
	page := fixturePage(t, fixture, false, "")
	var response map[string]any
	if err := json.Unmarshal(page, &response); err != nil {
		t.Fatalf("decode fixture page: %v", err)
	}
	edges := response["meetingRecordLists"].(map[string]any)["edges"].([]any)
	edges[0].(map[string]any)["node"].(map[string]any)["startTime"] = "not-a-timestamp"
	page, err := json.Marshal(response)
	if err != nil {
		t.Fatalf("encode invalid-timestamp fixture page: %v", err)
	}

	recorder := telemetrytest.New()
	c := New(&fakeQuery{responses: []json.RawMessage{page}}, filepath.Join(t.TempDir(), "state"), "tenant-a")
	if err := c.Collect(context.Background(), recorder.Emitter()); err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	if got := len(recorder.Logs()); got != 1 {
		t.Errorf("emitted logs = %d, want 1 after invalid timestamp is dropped", got)
	}
}

func TestCollectQueryUsesLiveSchemaTenantVariableType(t *testing.T) {
	queryClient := &captureQuery{response: json.RawMessage(`{"meetingRecordLists":{"pageInfo":{"hasNextPage":false},"edges":[]}}`)}
	c := New(queryClient, filepath.Join(t.TempDir(), "state"), "tenant-a")
	if err := c.Collect(context.Background(), telemetrytest.New().Emitter()); err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	if !strings.Contains(queryClient.query, "$tenantID: String!") {
		t.Fatalf("CDR query = %q, want tenantID declared as String!", queryClient.query)
	}
}

func TestRegisterUsesConfiguredInterval(t *testing.T) {
	registry := collector.NewRegistry()
	cfg := config.Default()
	cfg.Lens.Tenants = []string{"tenant-a"}
	cfg.State.Dir = t.TempDir()
	Register(collector.Deps{Config: &cfg, Registry: registry, Services: map[string]any{"lensclient": &fakeQuery{}}})
	entries := registry.Entries()
	if len(entries) != 1 {
		t.Fatalf("registered collectors = %d, want 1", len(entries))
	}
	if got := entries[0].ID(); got != collectorID {
		t.Errorf("ID() = %q, want %q", got, collectorID)
	}
	if got := entries[0].Interval(); got != config.Default().Collectors.LensCDR {
		t.Errorf("Interval() = %v, want default %v", got, config.Default().Collectors.LensCDR)
	}
}

type fakeQuery struct {
	responses []json.RawMessage
	n         int
}

type captureQuery struct {
	query    string
	response json.RawMessage
}

func (c *captureQuery) Query(_ context.Context, query string, _ any, out any) error {
	c.query = query
	return json.Unmarshal(c.response, out)
}

func (f *fakeQuery) Query(_ context.Context, _ string, _ any, out any) error {
	if f.n >= len(f.responses) {
		return nil
	}
	err := json.Unmarshal(f.responses[f.n], out)
	f.n++
	return err
}

func readFixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/cdr.json")
	if err != nil {
		t.Fatalf("read CDR fixture: %v", err)
	}
	return b
}

func fixturePage(t *testing.T, fixture []byte, hasNext bool, cursor string) json.RawMessage {
	t.Helper()
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(fixture, &envelope); err != nil {
		t.Fatalf("decode CDR fixture: %v", err)
	}
	var page map[string]any
	if err := json.Unmarshal(envelope.Data, &page); err != nil {
		t.Fatalf("decode CDR fixture data: %v", err)
	}
	info := page["meetingRecordLists"].(map[string]any)["pageInfo"].(map[string]any)
	info["hasNextPage"] = hasNext
	info["endCursor"] = cursor
	out, err := json.Marshal(page)
	if err != nil {
		t.Fatalf("encode CDR page: %v", err)
	}
	return out
}
