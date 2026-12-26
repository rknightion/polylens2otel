package lens

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rknightion/polylens2otel/internal/collector"
	"github.com/rknightion/polylens2otel/internal/config"
	"github.com/rknightion/polylens2otel/internal/lensclient"
	"github.com/rknightion/polylens2otel/internal/telemetry/semconv"
	"github.com/rknightion/polylens2otel/internal/telemetrytest"
)

func TestFirmwareCollectorDeduplicatesProductLookups(t *testing.T) {
	var alphaRequests, betaRequests atomic.Int32
	var refreshed atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			_, _ = io.WriteString(w, `{"access_token":"fixture","expires_in":3600}`)
			return
		}
		var req struct {
			Query     string                     `json:"query"`
			Variables map[string]json.RawMessage `json:"variables"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		if strings.Contains(req.Query, "deviceSearch") {
			_, _ = io.WriteString(w, `{"data":{"tenant":{"inventory":{"deviceSearch":{"edges":[
				{"node":{"id":"device-a","productId":"alpha","softwareVersion":"1"}},
				{"node":{"id":"device-b","productId":"alpha","softwareVersion":"2"}},
				{"node":{"id":"device-c","productId":"beta","softwareVersion":"3"}}
			]}}}}}`)
			return
		}
		var version string
		switch string(req.Variables["pid"]) {
		case `"alpha"`:
			alphaRequests.Add(1)
			version = "1"
			if refreshed.Load() {
				version = "2"
			}
		case `"beta"`:
			betaRequests.Add(1)
			if !refreshed.Load() {
				http.Error(w, "firmware unavailable", http.StatusServiceUnavailable)
				return
			}
			version = "3"
		default:
			http.Error(w, "unknown product", http.StatusBadRequest)
			return
		}
		_, _ = fmt.Fprintf(w, `{"data":{"availableProductSoftwareByPid":{"version":%q}}}`, version)
	}))
	defer server.Close()

	client, err := lensclient.New(lensclient.Config{
		TokenURL: server.URL + "/token", GraphQLURL: server.URL + "/graphql",
		ClientID: "fixture-client", ClientSecret: "fixture-secret", HTTPClient: server.Client(),
		MaxAttempts: 2, MinBackoff: time.Millisecond, MaxBackoff: time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	registry := collector.NewRegistry()
	Register(collector.Deps{
		Registry: registry, Services: map[string]any{serviceName: client},
		Config: &config.Config{
			Lens:        config.LensConfig{Tenants: []string{"tenant-a"}},
			Collectors:  config.CollectorConfig{LensFirmware: time.Minute},
			Cardinality: config.CardinalityConfig{MaxDevices: 3},
		},
	})
	firmware := collectorByID(t, registry, firmwareID)

	for _, poll := range []struct {
		name     string
		refresh  bool
		betaPOST int32
		want     map[string]float64
	}{
		{"failed", false, 2, map[string]float64{"device-a": 1, "device-b": 0}},
		{"recovered", true, 1, map[string]float64{"device-a": 0, "device-b": 1, "device-c": 1}},
	} {
		t.Run(poll.name, func(t *testing.T) {
			refreshed.Store(poll.refresh)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			recorder := telemetrytest.New()
			err := collector.NewScheduler(recorder.Emitter(), slog.Default()).RunOnce(ctx, firmware)
			if poll.refresh {
				if err != nil {
					t.Fatalf("RunOnce() error = %v", err)
				}
			} else {
				var httpErr *lensclient.HTTPError
				if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusServiceUnavailable {
					t.Fatalf("RunOnce() error = %v, want HTTP 503", err)
				}
			}

			got := map[string]float64{}
			for _, metric := range recorder.Metrics() {
				if metric.Name == semconv.PolylensDeviceFirmwareCurrentName {
					got[metric.Attrs[string(semconv.DeviceIDKey)]] = metric.Value
				}
			}
			if !maps.Equal(got, poll.want) {
				t.Errorf("firmware-current gauges = %v, want %v", got, poll.want)
			}
			if got := alphaRequests.Swap(0); got != 1 {
				t.Errorf("alpha firmware HTTP requests = %d, want 1", got)
			}
			if got := betaRequests.Swap(0); got != poll.betaPOST {
				t.Errorf("beta firmware HTTP requests = %d, want %d", got, poll.betaPOST)
			}
		})
	}
}
