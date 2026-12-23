package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRuntimePhoneTickerPeriods(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/token":
			_, _ = w.Write([]byte(`{"access_token":"canary","expires_in":3600}`))
		case "/graphql":
			_, _ = w.Write([]byte(`{"data":{"tenants":[{"id":"test"}],"tenant":{"inventory":{"deviceSearch":{"edges":[]}}},"meetingRecordLists":{"edges":[]}}}`))
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("PL2O_LENS__TOKEN_URL", srv.URL+"/token")
	t.Setenv("PL2O_LENS__GRAPHQL_URL", srv.URL+"/graphql")
	t.Setenv("PL2O_LENS__STREAM__ENABLED", "false")
	t.Setenv("PL2O_PHONE__AUTH__PASSWORD", t.Name())
	t.Setenv("PL2O_OTLP__ENDPOINT", srv.URL)
	t.Setenv("PL2O_OTLP__PROTOCOL", "http")
	t.Setenv("PL2O_HEALTH__LISTEN", "127.0.0.1:0")
	t.Setenv("PL2O_LOG__FORMAT", "json")
	t.Setenv("PL2O_LOG__LEVEL", "info")
	t.Setenv("PL2O_PROFILING__PYROSCOPE__ENDPOINT", "")

	for _, lens := range []struct {
		name, id, secret string
	}{
		{name: "lens_enabled", id: "test", secret: t.Name()},
		{name: "lens_disabled"},
	} {
		t.Run(lens.name, func(t *testing.T) {
			t.Setenv("PL2O_LENS__CLIENT_ID", lens.id)
			t.Setenv("PL2O_LENS__CLIENT_SECRET", lens.secret)
			check := func(t *testing.T, phoneEnabled bool, periods, wantKey string) {
				t.Helper()
				t.Setenv("PL2O_PHONE__ENABLED", fmt.Sprint(phoneEnabled))
				dir := t.TempDir()
				stateDir := filepath.Join(dir, "state")
				t.Setenv("PL2O_STATE__DIR", stateDir)
				path := filepath.Join(dir, "config.yaml")
				yaml := "{}\n"
				if periods != "" {
					yaml = "collectors:\n" + periods
				}
				if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				stderr := &startupBuffer{cancel: cancel}
				code := run(ctx, []string{"-config", path}, &bytes.Buffer{}, stderr)
				output := stderr.String()
				if wantKey == "" {
					if code != 0 || ctx.Err() != context.Canceled {
						t.Fatalf("runtime did not start cleanly (exit %d): %s", code, output)
					}
					return
				}
				want := "validate configuration: collectors." + wantKey + " must be positive"
				if code != 1 || !strings.Contains(output, want) {
					t.Fatalf("want %q before startup (exit %d): %s", want, code, output)
				}
				if _, err := os.Stat(stateDir); !os.IsNotExist(err) {
					t.Fatalf("validation did not stop startup before state directory setup: stat error = %v", err)
				}
			}

			for _, key := range []string{"phone_status", "phone_lines", "phone_config"} {
				for _, period := range []string{"0s", "-1s"} {
					t.Run(key+"/"+period, func(t *testing.T) {
						check(t, true, "  "+key+": "+period+"\n", key)
					})
				}
			}
			t.Run("phone_disabled", func(t *testing.T) {
				check(t, false, "  phone_status: 0s\n  phone_lines: -1s\n  phone_config: 0s\n", "")
			})
			t.Run("configured", func(t *testing.T) {
				check(t, true, "  phone_status: 17s\n  phone_lines: 18s\n  phone_config: 19s\n", "")
			})
			t.Run("defaults", func(t *testing.T) { check(t, true, "", "") })
			t.Run("lens_period_zero", func(t *testing.T) {
				var wantKey string
				if lens.id != "" {
					wantKey = "lens_devices"
				}
				check(t, true, "  lens_devices: 0s\n", wantKey)
			})
		})
	}
}
