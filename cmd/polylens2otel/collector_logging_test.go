package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCollectorWarningsRespectLogSettings(t *testing.T) {
	const failure = "synthetic CDR query failure"
	for _, tc := range []struct {
		name, level string
		wantWarning bool
	}{
		{name: "default", wantWarning: true},
		{name: "error", level: "error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var cdrPolls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/token":
					_, _ = io.WriteString(w, `{"access_token":"synthetic-token","expires_in":3600}`)
				case "/graphql":
					var body struct{ Query string }
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						http.Error(w, "invalid GraphQL request", http.StatusBadRequest)
						return
					}
					if strings.Contains(body.Query, "meetingRecordLists") {
						// The scheduler starts its second poll only after logging the first failure.
						if cdrPolls.Add(1) == 2 {
							defer cancel()
						}
						_ = json.NewEncoder(w).Encode(map[string]any{"errors": []map[string]string{{"message": failure}}})
						return
					}
					_, _ = io.WriteString(w, `{"data":{"tenants":[{"id":"test"}],"tenant":{"inventory":{"deviceSearch":{"edges":[]}}}}}`)
				default:
					w.WriteHeader(http.StatusOK) // Local OTLP sink.
				}
			}))
			defer srv.Close()
			t.Setenv("PL2O_LENS__CLIENT_ID", "test")
			t.Setenv("PL2O_LENS__CLIENT_SECRET", t.Name())
			t.Setenv("PL2O_LENS__TOKEN_URL", srv.URL+"/token")
			t.Setenv("PL2O_LENS__GRAPHQL_URL", srv.URL+"/graphql")
			t.Setenv("PL2O_LENS__STREAM__ENABLED", "false")
			t.Setenv("PL2O_PHONE__ENABLED", "false")
			t.Setenv("PL2O_OTLP__ENDPOINT", srv.URL)
			t.Setenv("PL2O_HEALTH__LISTEN", "127.0.0.1:0")
			t.Setenv("PL2O_STATE__DIR", t.TempDir())
			t.Setenv("PL2O_COLLECTORS__LENS_CDR", "20ms")
			if tc.level != "" {
				t.Setenv("PL2O_LOG__LEVEL", tc.level)
			}

			var stderr syncBuffer
			if code := run(ctx, nil, io.Discard, &stderr); code != 0 || cdrPolls.Load() < 2 {
				t.Fatalf("runtime exit = %d after %d CDR queries: %s", code, cdrPolls.Load(), stderr.String())
			}
			var warned bool
			for line := range strings.SplitSeq(stderr.String(), "\n") {
				if !strings.Contains(line, "collector run failed") {
					continue
				}
				if !tc.wantWarning {
					t.Fatalf("unexpected collector warning at log.level=error: %s", line)
				}
				var entry map[string]string
				if err := json.Unmarshal([]byte(line), &entry); err != nil {
					t.Fatalf("collector warning is not JSON: %s", line)
				}
				if entry["collector"] == "lens.cdr" && entry["level"] == "WARN" && strings.Contains(entry["error"], failure) {
					warned = true
				}
			}
			if tc.wantWarning && !warned {
				t.Fatalf("missing JSON warning for the failed CDR collector run: %s", stderr.String())
			}
		})
	}
}
