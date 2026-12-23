package lenscdr

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/rknightion/polylens2otel/internal/telemetry/semconv"
	"github.com/rknightion/polylens2otel/internal/telemetrytest"
)

func TestCollectPaginationRejectsRepeatedCursor(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cursors []string
	}{
		{"same_cursor", []string{"A", "A"}},
		{"cursor_cycle", []string{"A", "B", "A"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := &cdrPagingQuery{}
			for _, cursor := range tc.cursors {
				query.responses = append(query.responses, json.RawMessage(fmt.Sprintf(`{"meetingRecordLists":{"pageInfo":{"hasNextPage":true,"endCursor":%q},"edges":[{"node":{"deviceId":"device-a","startTime":"2025-01-01T00:00:00Z","endTime":"2025-01-01T00:01:00Z"}}]}}`, cursor)))
			}
			terminal := json.RawMessage(`{"meetingRecordLists":{"pageInfo":{"hasNextPage":false},"edges":[]}}`)
			// A terminal page keeps the reproducer finite even without cycle detection.
			query.responses = append(query.responses, terminal)
			c := New(query, t.TempDir(), "tenant-a")

			err := c.Collect(t.Context(), telemetrytest.New().Emitter())
			if got := len(query.after); got != len(tc.cursors) {
				t.Errorf("followed a repeated cursor: made %d page requests, want %d", got, len(tc.cursors))
			}
			if err == nil || !strings.Contains(err.Error(), "repeated endCursor") {
				t.Fatalf("Collect() error = %v, want a repeated endCursor error", err)
			}
			wantAfter := append([]string{""}, tc.cursors[:len(tc.cursors)-1]...)
			if !slices.Equal(query.after, wantAfter) {
				t.Errorf("after variables = %q, want %q", query.after, wantAfter)
			}

			// A complete retry can use the same cursors. It must replay the row from the failed run.
			query.responses[len(tc.cursors)-1] = terminal
			query.n, query.after = 0, nil
			retry := telemetrytest.New()
			if err := c.Collect(t.Context(), retry.Emitter()); err != nil {
				t.Fatalf("retry Collect() error = %v", err)
			}
			if !slices.Equal(query.after, wantAfter) {
				t.Errorf("retry after variables = %q, want %q", query.after, wantAfter)
			}
			logs := retry.Logs()
			if len(logs) != 1 || logs[0].Attrs[string(semconv.DeviceIDKey)] != "device-a" {
				t.Errorf("retry logs = %+v, want one CDR for device-a", logs)
			}
		})
	}
}

type cdrPagingQuery struct {
	fakeQuery
	after []string
}

func (q *cdrPagingQuery) Query(ctx context.Context, query string, vars any, out any) error {
	body, err := json.Marshal(vars)
	if err != nil {
		return err
	}
	var request struct {
		After string `json:"after"`
	}
	if err := json.Unmarshal(body, &request); err != nil {
		return err
	}
	q.after = append(q.after, request.After)
	return q.fakeQuery.Query(ctx, query, vars, out)
}
