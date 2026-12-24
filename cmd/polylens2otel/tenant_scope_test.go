package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rknightion/polylens2otel/internal/phoneclient"
	"github.com/rknightion/polylens2otel/internal/phonetarget"
)

func TestRuntimeTenantScope(t *testing.T) {
	for _, pair := range os.Environ() {
		key, _, _ := strings.Cut(pair, "=")
		if strings.HasPrefix(key, "PL2O_") {
			t.Setenv(key, "")
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		name, yaml, reject string
		lens               bool
		discovered         []string
		want               []string
		discover           int
	}{
		{name: "configured", yaml: "tenants: [tenant-b, tenant-b, ' tenant-a  ', ' ', tenant-a]", lens: true, want: []string{"tenant-b", "tenant-a"}},
		{name: "omitted", lens: true, want: []string{"tenant-discovered"}, discover: 1},
		{name: "empty", yaml: "tenants: []", lens: true, want: []string{"tenant-discovered"}, discover: 1},
		{name: "discovered normalized", lens: true, discovered: []string{"tenant-b", "tenant-b", " tenant-a  ", " ", "tenant-a"}, want: []string{"tenant-b", "tenant-a"}, discover: 1},
		{name: "blank", yaml: "tenants: ['', '  ']", lens: true, reject: "lens.tenants must contain at least one non-blank ID"},
		{name: "static", yaml: "tenants: [' tenant-a ', '', tenant-a]", want: []string{"tenant-a"}},
		{name: "static default", want: []string{"_discovery"}},
		{name: "static multiple", yaml: "tenants: [tenant-a, tenant-b]", reject: "supports at most one lens.tenants entry"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var inventory, cdr []string
			var listTenants, tokens int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/token":
					tokens++
					fmt.Fprint(w, `{"access_token":"canary","expires_in":3600}`)
				case "/graphql":
					var req struct {
						Query     string
						Variables struct{ TenantID string }
					}
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						t.Error(err)
						http.Error(w, "invalid request", http.StatusBadRequest)
						return
					}
					switch {
					case strings.Contains(req.Query, "query Devices"):
						inventory = append(inventory, req.Variables.TenantID)
						fmt.Fprint(w, `{"data":{"tenant":{"inventory":{"deviceSearch":{"edges":[]}}}}}`)
					case strings.Contains(req.Query, "query MeetingRecordLists"):
						cdr = append(cdr, req.Variables.TenantID)
						fmt.Fprint(w, `{"data":{"meetingRecordLists":{"edges":[]}}}`)
					default:
						listTenants++
						ids := tc.discovered
						if len(ids) == 0 {
							ids = []string{"tenant-discovered"}
						}
						type tenantRow struct {
							ID string `json:"id"`
						}
						rows := make([]tenantRow, 0, len(ids))
						for _, id := range ids {
							rows = append(rows, tenantRow{ID: id})
						}
						if err := json.NewEncoder(w).Encode(map[string]any{
							"data": map[string]any{"tenants": rows},
						}); err != nil {
							t.Error(err)
						}
					}
				}
			}))
			defer srv.Close()
			root := t.TempDir()
			state := filepath.Join(root, "state")
			path := filepath.Join(root, "config.yaml")
			if tc.yaml != "" {
				if err := os.WriteFile(path, []byte("lens:\n  "+tc.yaml+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				path = ""
			}
			t.Setenv("PL2O_HEALTH__LISTEN", "127.0.0.1:0")
			t.Setenv("PL2O_OTLP__ENDPOINT", srv.URL)
			t.Setenv("PL2O_OTLP__PROTOCOL", "http")
			t.Setenv("PL2O_LOG__FORMAT", "json")
			t.Setenv("PL2O_LOG__LEVEL", "info")
			t.Setenv("PL2O_STATE__DIR", state)
			t.Setenv("PL2O_LENS__STREAM__ENABLED", "false")
			t.Setenv("PL2O_LENS__TOKEN_URL", srv.URL+"/token")
			t.Setenv("PL2O_LENS__GRAPHQL_URL", srv.URL+"/graphql")
			if tc.lens {
				t.Setenv("PL2O_LENS__CLIENT_ID", "synthetic")
				t.Setenv("PL2O_LENS__CLIENT_SECRET", t.Name())
				t.Setenv("PL2O_PHONE__ENABLED", "false")
			} else {
				t.Setenv("PL2O_PHONE__AUTH__PASSWORD", t.Name())
				t.Setenv("PL2O_PHONE__AUTH__FROM_LENS_POLICY", "false")
				t.Setenv("PL2O_PHONE__TARGETS__482567000001", "phone.example")
			}

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			stopAtStartup := cancel
			if tc.lens && tc.reject == "" {
				stopAtStartup = func() {} // Let the scheduler complete the initial polls.
				waiter := make(chan struct{})
				defer func() {
					cancel()
					<-waiter
				}()
				go func() {
					defer close(waiter)
					ticker := time.NewTicker(10 * time.Millisecond)
					defer ticker.Stop()
					for {
						select {
						case <-ctx.Done():
							return
						case <-ticker.C:
							checkpoints, _ := os.ReadDir(filepath.Join(state, "lens.cdr"))
							mu.Lock()
							polled := len(inventory) >= 4*len(tc.want)
							mu.Unlock()
							if len(checkpoints) >= len(tc.want) && polled {
								cancel()
								return
							}
						}
					}
				}()
			}
			stderr := &startupBuffer{cancel: stopAtStartup}
			probes := 0
			code := runWithPhoneFactory(ctx, []string{"-config", path}, io.Discard, stderr, func(phoneclient.Config) (phonetarget.API, error) {
				probes++
				return staticPhoneAPI{}, nil
			})
			output := stderr.String()
			mu.Lock()
			defer mu.Unlock()
			if tc.reject != "" {
				if code != 1 || !strings.Contains(output, tc.reject) || tokens != 0 || probes != 0 {
					t.Fatalf("want configuration rejection before network I/O (exit %d, token requests %d, phone targets %d): %s", code, tokens, probes, output)
				}
				if _, err := os.Stat(state); !os.IsNotExist(err) {
					t.Fatalf("state directory should not be created: %v", err)
				}
				return
			}
			if code != 0 || ctx.Err() != context.Canceled || !strings.Contains(output, `"msg":"polylens2otel started"`) {
				t.Fatalf("runtime did not complete startup and polling (exit %d, context %v): %s", code, ctx.Err(), output)
			}
			if !tc.lens {
				if probes != 1 || tokens != 0 || !strings.Contains(output, `"tenants":1`) {
					t.Fatalf("want one static target in one tenant (phone targets %d, token requests %d): %s", probes, tokens, output)
				}
				return
			}
			// Three Lens polling collectors and self-observation are shared; only CDR is registered per tenant.
			if !strings.Contains(output, fmt.Sprintf(`"collectors":%d,`, 4+len(tc.want))) {
				t.Errorf("runtime did not register exactly one CDR collector per tenant: %s", output)
			}
			if listTenants != tc.discover || len(inventory) < len(tc.want) || !slices.Equal(inventory[:len(tc.want)], tc.want) {
				t.Errorf("tenant discovery calls = %d, inventory requests = %q; want %d tenant discovery calls and startup inventory in order %q", listTenants, inventory, tc.discover, tc.want)
			}
			wantInventory := slices.Repeat(tc.want, 4) // Startup, devices, active calls and firmware.
			if !slices.Equal(slices.Sorted(slices.Values(inventory)), slices.Sorted(slices.Values(wantInventory))) {
				t.Errorf("inventory requests = %q; want one per tenant at startup and on each Lens poll", inventory)
			}
			if !slices.Equal(slices.Sorted(slices.Values(cdr)), slices.Sorted(slices.Values(tc.want))) {
				t.Errorf("scheduled CDR queries = %q, want exactly one per tenant %q", cdr, tc.want)
			}
			if files, err := os.ReadDir(filepath.Join(state, "lens.cdr")); err != nil || len(files) != len(tc.want) {
				t.Errorf("CDR checkpoint files = %d, want %d: %v", len(files), len(tc.want), err)
			}
		})
	}
}
