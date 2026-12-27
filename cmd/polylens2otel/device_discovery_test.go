package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	lognoop "go.opentelemetry.io/otel/log/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/rknightion/polylens2otel/internal/collector"
	lenscollector "github.com/rknightion/polylens2otel/internal/collectors/lens"
	phonecollector "github.com/rknightion/polylens2otel/internal/collectors/phone"
	"github.com/rknightion/polylens2otel/internal/config"
	"github.com/rknightion/polylens2otel/internal/lensclient"
	"github.com/rknightion/polylens2otel/internal/phoneclient"
	"github.com/rknightion/polylens2otel/internal/phonetarget"
	"github.com/rknightion/polylens2otel/internal/telemetry"
	"github.com/rknightion/polylens2otel/internal/telemetry/semconv"
	"github.com/rknightion/polylens2otel/internal/telemetrytest"
)

func TestRuntimeRefreshesPhoneTargetsAndStream(t *testing.T) {
	var inventory atomic.Int32
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	subscriptions := make(chan []string, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/stream":
			recordDiscoverySubscription(ctx, w, r, subscriptions)
		case "/token":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"access_token":"canary","expires_in":3600}`)
		case "/graphql":
			w.Header().Set("Content-Type", "application/json")
			var edges string
			switch inventory.Load() {
			case 1:
				edges = `{"node":{"id":"moving","internalIp":"old.example"}},{"node":{"id":"pinned","internalIp":"ignored.example"}}`
			case 2:
				edges = `{"node":{"id":"moving","internalIp":"new.example"}},{"node":{"id":"pinned","internalIp":"ignored.example"}}`
			case 3:
				w.WriteHeader(http.StatusBadRequest)
				return
			case 4:
				edges = `{"node":{"id":"moving","internalIp":"new.example"}},{"node":{"id":"pinned","internalIp":"ignored.example"}},{"node":{"id":"overflow","internalIp":"overflow.example"}}`
			case 5:
				edges = `{"node":{"id":"moving","internalIp":"new.example"}}`
			}
			fmt.Fprintf(w, `{"data":{"tenant":{"inventory":{"deviceSearch":{"edges":[%s]}}}}}`, edges)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	t.Cleanup(srv.Close)
	for key, value := range map[string]string{
		"LENS__CLIENT_ID": "test", "LENS__CLIENT_SECRET": t.Name(), "LENS__TENANTS": "test",
		"LENS__TOKEN_URL": srv.URL + "/token", "LENS__GRAPHQL_URL": srv.URL + "/graphql",
		"LENS__STREAM__ENABLED": "true", "LENS__WEBSOCKET_URL": "ws" + strings.TrimPrefix(srv.URL, "http") + "/stream",
		"PHONE__ENABLED": "true", "PHONE__AUTH__FROM_LENS_POLICY": "false", "PHONE__AUTH__PASSWORD": t.Name(),
		"PHONE__TARGETS__PINNED": "override.example", "PHONE__CONFIG_PARAMS": "reg.1.address",
		"OTLP__ENDPOINT": srv.URL, "OTLP__PROTOCOL": "http", "OTLP__INSECURE": "true",
		"HEALTH__LISTEN": "127.0.0.1:0", "STATE__DIR": t.TempDir(), "CARDINALITY__MAX_DEVICES": "2",
		"PROFILING__PYROSCOPE__ENDPOINT": "", "COLLECTORS__LENS_DEVICES": "100ms", "COLLECTORS__PHONE_STATUS": "20ms",
		"COLLECTORS__PHONE_LINES": "20ms", "COLLECTORS__PHONE_CONFIG": "20ms", "COLLECTORS__PHONE_CALL_LOGS": "20ms",
		"COLLECTORS__PHONE_NETWORK_INFO": "20ms", "LOG__FORMAT": "json", "LOG__LEVEL": "info",
	} {
		t.Setenv("PL2O_"+key, value)
	}
	polled := make(chan discoveryPoll, 256)
	done := make(chan struct{})
	var exit int
	stderr := discoveryLog{started: make(chan struct{}), rejected: make(chan struct{}, 1)}
	go func() {
		defer close(done)
		exit = runWithPhoneFactory(ctx, nil, io.Discard, &stderr, func(cfg phoneclient.Config) (phonetarget.API, error) {
			return discoveryPhone{address: cfg.BaseURL, polled: polled}, nil
		})
	}()
	defer func() {
		cancel()
		<-done
		if exit != 0 {
			t.Errorf("runtime exited %d: %s", exit, stderr.String())
		}
	}()
	select {
	case <-stderr.started:
	case <-ctx.Done():
		t.Fatalf("runtime did not start with zero devices: %s", stderr.String())
	}
	if len(subscriptions) != 0 || len(polled) != 0 {
		t.Fatal("empty inventory started collecting or subscribed")
	}
	wantSubscription := func(want ...string) {
		t.Helper()
		select {
		case got := <-subscriptions:
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Fatalf("stream device IDs = %v, want %v", got, want)
			}
		case <-ctx.Done():
			t.Fatalf("stream did not subscribe to %v after Lens rediscovery", want)
		}
	}
	wantPolls := func(address string) {
		t.Helper()
		remaining := map[string]bool{"status": true, "lines": true, "config": true, "call logs": true, "network info": true}
		for len(remaining) > 0 {
			select {
			case got := <-polled:
				if got.address == address {
					delete(remaining, got.operation)
				}
				if got.address == "https://ignored.example" || got.address == "https://overflow.example" {
					t.Fatalf("polled unexpected target %s", got.address)
				}
			case <-ctx.Done():
				t.Fatalf("%s was not polled for %v", address, remaining)
			}
		}
	}
	inventory.Store(1)
	wantSubscription("moving", "pinned")
	wantPolls("https://old.example")
	wantPolls("https://override.example")

	inventory.Store(2)
	wantSubscription("moving", "pinned") // A new session even though the set of IDs is unchanged.
	wantPolls("https://new.example")

	for _, phase := range []int32{3, 4} { // Lens failure, then a successful response over the cap.
		for range len(stderr.rejected) {
			<-stderr.rejected
		}
		inventory.Store(phase)
		select {
		case <-stderr.rejected:
		case <-ctx.Done():
			t.Fatalf("runtime did not reject inventory in phase %d", phase)
		}
		// Observe fresh polls, rather than queued polls from the previous step.
		for range len(polled) {
			<-polled
		}
		wantPolls("https://new.example")
		wantPolls("https://override.example")
	}

	inventory.Store(5)
	wantSubscription("moving")
}

func recordDiscoverySubscription(ctx context.Context, w http.ResponseWriter, r *http.Request, subscriptions chan<- []string) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"graphql-transport-ws"}})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	var init struct{ Type string }
	if wsjson.Read(ctx, conn, &init) != nil || init.Type != "connection_init" {
		return
	}
	if wsjson.Write(ctx, conn, map[string]string{"type": "connection_ack"}) != nil {
		return
	}
	var subscribe struct {
		Type    string
		Payload struct {
			Variables struct{ DeviceIDs []string }
		}
	}
	if wsjson.Read(ctx, conn, &subscribe) != nil || subscribe.Type != "subscribe" {
		return
	}
	select {
	case subscriptions <- subscribe.Payload.Variables.DeviceIDs:
	case <-ctx.Done():
	}
	conn.Read(ctx)
}

type discoveryLog struct {
	syncBuffer
	started, rejected chan struct{}
}

func (b *discoveryLog) Write(p []byte) (int, error) {
	switch {
	case strings.Contains(string(p), `"msg":"polylens2otel started"`):
		close(b.started)
	case strings.Contains(string(p), `"msg":"could not refresh Lens devices"`):
		select {
		case b.rejected <- struct{}{}:
		default:
		}
	}
	return b.syncBuffer.Write(p)
}

type discoveryPoll struct{ address, operation string }

type discoveryPhone struct {
	phoneProbeAPI
	address string
	polled  chan<- discoveryPoll
}

func (p discoveryPhone) Probe(context.Context) (phoneclient.State, error) {
	return phoneclient.StateOK, nil
}
func (p discoveryPhone) record(op string) {
	select {
	case p.polled <- discoveryPoll{p.address, op}:
	default:
	}
}
func (p discoveryPhone) NetworkStats(ctx context.Context) (phoneclient.NetworkStats, error) {
	p.record("status")
	return p.phoneProbeAPI.NetworkStats(ctx)
}
func (p discoveryPhone) NetworkInfo(ctx context.Context) (phoneclient.NetworkInfo, error) {
	p.record("network info")
	return p.phoneProbeAPI.NetworkInfo(ctx)
}
func (p discoveryPhone) CallLogs(ctx context.Context) (phoneclient.CallLogs, error) {
	p.record("call logs")
	return p.phoneProbeAPI.CallLogs(ctx)
}
func (p discoveryPhone) LineInfo(ctx context.Context) ([]phoneclient.Line, error) {
	p.record("lines")
	return p.phoneProbeAPI.LineInfo(ctx)
}
func (p discoveryPhone) ConfigGet(ctx context.Context, params []string) (map[string]phoneclient.ConfigParam, []string, error) {
	if slices.Equal(params, []string{"reg.1.address"}) {
		p.record("config")
	}
	return p.phoneProbeAPI.ConfigGet(ctx, params)
}

func TestStreamedAndPolledDeviceMetricsShareModelAndSite(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	var phase atomic.Int32
	var wsConnections atomic.Int32
	subscribed := make(chan struct{}, 4)
	sendFrame := make(chan bool, 4)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"access_token":"canary","expires_in":3600}`)
		case "/graphql":
			w.Header().Set("Content-Type", "application/json")
			model, siteName := "Edge E350", "Home"
			if phase.Load() > 0 {
				model, siteName = "Edge E350 Rev2", "Office"
			}
			fmt.Fprintf(w, `{"data":{"tenant":{"inventory":{"deviceSearch":{"edges":[{"node":{
				"id":"482567139733","name":"deskie","connected":true,
				"internalIp":"192.0.2.139","externalIp":"198.51.100.31",
				"hardwareModel":%q,"productId":"PID-EDGE-E350",
				"macAddress":"48:25:67:13:97:33","softwareVersion":"8.6.0.1321","softwareBuild":"1321",
				"site":{"id":"site-1","name":%q}
			}}]}}}}}`, model, siteName)
		case "/stream":
			wsConnections.Add(1)
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"graphql-transport-ws"}})
			if err != nil {
				return
			}
			defer conn.CloseNow()
			var init struct{ Type string }
			if wsjson.Read(ctx, conn, &init) != nil || init.Type != "connection_init" {
				return
			}
			if wsjson.Write(ctx, conn, map[string]string{"type": "connection_ack"}) != nil {
				return
			}
			var sub struct{ Type string }
			if wsjson.Read(ctx, conn, &sub) != nil || sub.Type != "subscribe" {
				return
			}
			subscribed <- struct{}{}
			for {
				select {
				case <-ctx.Done():
					return
				case connected := <-sendFrame:
					frame := map[string]any{
						"id":   "1",
						"type": "next",
						"payload": map[string]any{
							"data": map[string]any{
								"deviceStream": map[string]any{
									"connected":  connected,
									"externalIp": "198.51.100.31",
									"id":         "482567139733",
									"macAddress": "48:25:67:13:97:33",
									"name":       "deskie",
									"productId":  "PID-EDGE-E350",
									"siteId":     "site-1",
									"tenantId":   "tenant-a",
								},
							},
						},
					}
					if wsjson.Write(ctx, conn, frame) != nil {
						return
					}
				}
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() {
		if err := provider.Shutdown(context.Background()); err != nil {
			t.Errorf("shutdown meter provider: %v", err)
		}
	})
	emitter := telemetry.NewEmitter(
		provider.Meter("test"),
		lognoop.NewLoggerProvider().Logger("test"),
		tracenoop.NewTracerProvider().Tracer("test"),
	)

	lens, err := lensclient.New(lensclient.Config{
		TokenURL: srv.URL + "/token", GraphQLURL: srv.URL + "/graphql",
		ClientID: "test", ClientSecret: "secret", PageSize: 50,
		MaxAttempts: 1, MinBackoff: time.Millisecond, MaxBackoff: time.Millisecond,
		HTTPClient: srv.Client(), Emitter: emitter,
	})
	if err != nil {
		t.Fatalf("lensclient.New(): %v", err)
	}

	cfg := config.Default()
	cfg.Lens.Tenants = []string{"tenant-a"}
	cfg.Lens.WebSocketURL = "ws" + strings.TrimPrefix(srv.URL, "http") + "/stream"
	cfg.Lens.Stream.Enabled = true
	cfg.Lens.Stream.AckTimeout = time.Second
	cfg.Lens.Stream.MinBackoff = time.Millisecond
	cfg.Lens.Stream.MaxBackoff = 5 * time.Millisecond
	cfg.Collectors.LensDevices = 25 * time.Millisecond
	cfg.Cardinality.MaxDevices = 2

	registry := collector.NewRegistry()
	lenscollector.Register(collector.Deps{Config: &cfg, Registry: registry, Services: map[string]any{"lens": lens}})
	for _, entry := range registry.Entries() {
		if entry.ID() == "lens.devices" {
			if err := entry.Collect(ctx, emitter); err != nil {
				t.Fatalf("polled lens.devices Collect(): %v", err)
			}
		}
	}

	_, initialDevices, err := discoverDevices(ctx, lens, cfg.Lens.Tenants, cfg.Cardinality.MaxDevices)
	if err != nil {
		t.Fatalf("discoverDevices(): %v", err)
	}

	refreshed := make(chan []lensclient.Device, 8)
	done := make(chan error, 1)
	go func() {
		done <- refreshDevices(ctx, &cfg, lens, emitter, slog.New(slog.DiscardHandler), initialDevices, phonecollector.NewTargetSet(nil),
			func(_ context.Context, devices []lensclient.Device) ([]phonecollector.Target, error) {
				refreshed <- devices
				return nil, nil
			})
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("refreshDevices() error = %v", err)
		}
	}()

	select {
	case <-subscribed:
	case <-ctx.Done():
		t.Fatal("stream did not subscribe")
	}

	collectMetric := func() (connected []metricdata.DataPoint[float64], messages float64) {
		t.Helper()
		var rm metricdata.ResourceMetrics
		if err := reader.Collect(ctx, &rm); err != nil {
			t.Fatalf("reader.Collect(): %v", err)
		}
		for _, scope := range rm.ScopeMetrics {
			for _, m := range scope.Metrics {
				switch m.Name {
				case semconv.PolylensDeviceConnectedName:
					if g, ok := m.Data.(metricdata.Gauge[float64]); ok {
						connected = g.DataPoints
					}
				case semconv.StreamMessagesName:
					if s, ok := m.Data.(metricdata.Sum[float64]); ok {
						for _, pt := range s.DataPoints {
							messages += pt.Value
						}
					}
				}
			}
		}
		return connected, messages
	}
	waitForMessages := func(want float64) []metricdata.DataPoint[float64] {
		t.Helper()
		for {
			pts, msgs := collectMetric()
			if msgs >= want {
				return pts
			}
			select {
			case <-ctx.Done():
				t.Fatalf("timed out waiting for %v stream messages (got %v)", want, msgs)
			case <-time.After(5 * time.Millisecond):
			}
		}
	}

	sendFrame <- false
	pts := waitForMessages(1)
	if len(pts) != 1 {
		t.Fatalf("polylens.device.connected series count = %d, want 1 (streamed and polled must share device.model and site.name)", len(pts))
	}
	gotModel, _ := pts[0].Attributes.Value(semconv.DeviceModelKey)
	gotSite, _ := pts[0].Attributes.Value(semconv.SiteNameKey)
	if gotModel.AsString() != "Edge E350" || gotSite.AsString() != "Home" || pts[0].Value != 0 {
		t.Fatalf("series = (model=%q, site=%q, value=%v), want (Edge E350, Home, 0)", gotModel.AsString(), gotSite.AsString(), pts[0].Value)
	}

	phase.Store(1)
	for {
		select {
		case updated := <-refreshed:
			if len(updated) == 1 && updated[0].HardwareModel == "Edge E350 Rev2" && updated[0].Site != nil && updated[0].Site.Name == "Office" {
				goto sendSecondFrame
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for discovery metadata refresh")
		}
	}

sendSecondFrame:
	sendFrame <- true
	pts = waitForMessages(2)
	foundUpdated := false
	for _, pt := range pts {
		m, _ := pt.Attributes.Value(semconv.DeviceModelKey)
		s, _ := pt.Attributes.Value(semconv.SiteNameKey)
		if m.AsString() == "Edge E350 Rev2" && s.AsString() == "Office" && pt.Value == 1 {
			foundUpdated = true
		}
	}
	if !foundUpdated {
		t.Fatalf("stream did not emit updated metadata (Edge E350 Rev2, Office, 1); points = %+v", pts)
	}
	if got := wsConnections.Load(); got != 1 {
		t.Fatalf("websocket connections = %d, want 1 without restarting the stream on metadata refresh", got)
	}
}

func TestRefreshDevicesIsolatesInvalidLensAddress(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	var phase atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"access_token":"canary","expires_in":3600}`)
		case "/graphql":
			w.Header().Set("Content-Type", "application/json")
			if phase.Load() == 0 {
				fmt.Fprint(w, `{"data":{"tenant":{"inventory":{"deviceSearch":{"edges":[{"node":{"id":"good","internalIp":"192.0.2.10","macAddress":"48:25:67:90:8b:01"}}]}}}}}`)
				return
			}
			fmt.Fprint(w, `{"data":{"tenant":{"inventory":{"deviceSearch":{"edges":[
				{"node":{"id":"bad-lens","internalIp":"0.0.0.0","macAddress":"48:25:67:90:8b:02"}},
				{"node":{"id":"good","internalIp":"192.0.2.20","macAddress":"48:25:67:90:8b:01"}}
			]}}}}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	var logBuf syncBuffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	recorder := telemetrytest.New()
	emitter := newTenantEmitter(recorder.Emitter(), []string{"tenant-a"})

	lens, err := lensclient.New(lensclient.Config{
		TokenURL: srv.URL + "/token", GraphQLURL: srv.URL + "/graphql",
		ClientID: "test", ClientSecret: "secret", PageSize: 50,
		MaxAttempts: 1, MinBackoff: time.Millisecond, MaxBackoff: time.Millisecond,
		HTTPClient: srv.Client(), Emitter: emitter,
	})
	if err != nil {
		t.Fatalf("lensclient.New(): %v", err)
	}

	cfg := config.Default()
	cfg.Lens.Tenants = []string{"tenant-a"}
	cfg.Collectors.LensDevices = 20 * time.Millisecond
	cfg.Cardinality.MaxDevices = 4
	cfg.Phone.Auth.FromLensPolicy = false
	cfg.Phone.Auth.Password = "configured-password"

	_, initialDevices, err := discoverDevices(ctx, lens, cfg.Lens.Tenants, cfg.Cardinality.MaxDevices)
	if err != nil {
		t.Fatalf("discoverDevices(): %v", err)
	}
	polled := make(chan discoveryPoll, 64)
	resolve := func(ctx context.Context, devices []lensclient.Device) ([]phonecollector.Target, error) {
		return resolvePhoneTargetsWithFactory(ctx, &cfg, lens, emitter, logger, devices, func(got phoneclient.Config) (phonetarget.API, error) {
			return discoveryPhone{address: got.BaseURL, polled: polled}, nil
		})
	}
	initialTargets, err := resolve(ctx, initialDevices)
	if err != nil {
		t.Fatalf("initial resolve(): %v", err)
	}
	targetSet := phonecollector.NewTargetSet(initialTargets)
	registry := collector.NewRegistry()
	phonecollector.Register(collector.Deps{Config: &cfg, Registry: registry, Services: map[string]any{phonecollector.ServiceTargets: targetSet}})
	var statusCollector collector.Collector
	for _, entry := range registry.Entries() {
		if entry.ID() == "phone.status" {
			statusCollector = entry
			break
		}
	}
	if statusCollector == nil {
		t.Fatal("missing phone.status collector")
	}

	done := make(chan error, 1)
	go func() {
		done <- refreshDevices(ctx, &cfg, lens, emitter, logger, initialDevices, targetSet, resolve)
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("refreshDevices() error = %v", err)
		}
	}()

	phase.Store(1)
	for {
		if err := statusCollector.Collect(ctx, emitter); err != nil {
			t.Fatalf("phone.status Collect(): %v", err)
		}
		select {
		case got := <-polled:
			if got.address == "https://192.0.2.20" {
				goto refreshedTarget
			}
			if got.address == "https://0.0.0.0" {
				t.Fatalf("polled invalid address %s", got.address)
			}
		default:
		}
		select {
		case <-ctx.Done():
			t.Fatalf("targetSet did not update valid target during snapshot with invalid Lens address; logs=%s", logBuf.String())
		case <-time.After(10 * time.Millisecond):
		}
	}

refreshedTarget:
	if !strings.Contains(logBuf.String(), `"device_id":"bad-lens"`) {
		t.Fatalf("expected warning log for bad-lens, got %s", logBuf.String())
	}
	if !recorder.HasMetric(semconv.APIUnexpectedName, map[string]string{string(semconv.DeviceIDKey): "bad-lens"}, 1) {
		t.Fatal("missing api.unexpected metric for invalid Lens device during refresh")
	}
}
