package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rknightion/polylens2otel/internal/config"
	"github.com/rknightion/polylens2otel/internal/lensclient"
	"github.com/rknightion/polylens2otel/internal/phoneclient"
	"github.com/rknightion/polylens2otel/internal/phonetarget"
	"github.com/rknightion/polylens2otel/internal/telemetry/semconv"
	"github.com/rknightion/polylens2otel/internal/telemetrytest"
)

func TestVersionExitsWithoutConfiguration(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"-version"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "commit=") {
		t.Fatalf("version output = %q", stdout.String())
	}
}

func TestCheckConfigExitsWithoutStartingRuntime(t *testing.T) {
	// An occupied port makes even an attempt to start the health server fail.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		http.Error(w, "unexpected request", http.StatusBadRequest)
	}))
	defer server.Close()

	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("phone:\n  enabled: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(dir, "state")
	t.Setenv("PL2O_STATE__DIR", state)
	t.Setenv("PL2O_HEALTH__LISTEN", listener.Addr().String())
	t.Setenv("PL2O_OTLP__ENDPOINT", server.URL)
	t.Setenv("PL2O_LENS__CLIENT_ID", "test")
	t.Setenv("PL2O_LENS__CLIENT_SECRET", t.Name())
	t.Setenv("PL2O_LENS__TOKEN_URL", server.URL+"/token")
	t.Setenv("PL2O_LENS__GRAPHQL_URL", server.URL+"/graphql")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	var stdout, stderr bytes.Buffer
	if code := run(ctx, []string{"-config", path, "-check-config"}, &stdout, &stderr); code != 0 {
		t.Fatalf("-check-config exit = %d, want 0: %s", code, &stderr)
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Errorf("-check-config must not create state.dir; stat error = %v", err)
	}
	if got := requests.Load(); got != 0 {
		t.Errorf("-check-config made %d network requests, want 0", got)
	}
}

func TestCheckConfigNamesInvalidSettings(t *testing.T) {
	t.Setenv("PL2O_PHONE__ENABLED", "false")
	t.Setenv("PL2O_OTLP__ENDPOINT", "http://collector.example:4318")
	for _, tc := range []struct{ env, value, setting string }{
		{"PL2O_OTLP__PROTOCOL", "invalid", "otlp.protocol"},
		{"PL2O_LOG__LEVEL", "invalid", "log.level"},
		{"PL2O_LOG__FORMAT", "invalid", "log.format"},
		{"PL2O_STATE__DIR", "   ", "state.dir"},
		{"PL2O_PROFILING__PYROSCOPE__ENDPOINT", "http://pyroscope.example.invalid:4040", "profiling.pyroscope.endpoint"},
	} {
		t.Run(tc.setting, func(t *testing.T) {
			t.Setenv(tc.env, tc.value)
			var stdout, stderr bytes.Buffer
			if code := run(t.Context(), []string{"-check-config"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), tc.setting) {
				t.Fatalf("-check-config exit = %d, want 1 with %s named: %s", code, tc.setting, &stderr)
			}
		})
	}
}

func TestCheckConfigRejectsOtherExitModes(t *testing.T) {
	for _, other := range []string{"-healthcheck", "-version"} {
		t.Run(other, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(t.Context(), []string{"-check-config", other}, &stdout, &stderr); code != 2 {
				t.Fatalf("-check-config combined with %s exited %d, want 2: %s", other, code, &stderr)
			}
		})
	}
}

func TestExampleConfigPreflight(t *testing.T) {
	t.Setenv("PL2O_OTLP__ENDPOINT", "http://collector.example:4318")
	t.Setenv("PL2O_PHONE__AUTH__PASSWORD", t.Name())
	path := filepath.Join("..", "..", "config.example.yaml")
	for _, tc := range []struct{ name, id, secret string }{
		{name: "phone-only"},
		{name: "Lens", id: "test", secret: t.Name()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PL2O_LENS__CLIENT_ID", tc.id)
			t.Setenv("PL2O_LENS__CLIENT_SECRET", tc.secret)
			var stdout, stderr bytes.Buffer
			if code := run(t.Context(), []string{"-config", path, "-check-config"}, &stdout, &stderr); code != 0 {
				t.Errorf("example config preflight exit = %d, want 0: %s", code, &stderr)
			}
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if len(cfg.Phone.Targets) != 0 {
				t.Errorf("example config has %d active phone targets, want 0", len(cfg.Phone.Targets))
			}
		})
	}
}

func TestCheckConfigNamesEnvForMissingSettings(t *testing.T) {
	t.Setenv("PL2O_PHONE__ENABLED", "true")
	t.Setenv("PL2O_PHONE__AUTH__PASSWORD", "")
	t.Setenv("PL2O_OTLP__ENDPOINT", "")
	t.Setenv("PL2O_LENS__CLIENT_ID", "do-not-print")
	t.Setenv("PL2O_LENS__CLIENT_SECRET", "")
	t.Setenv("PL2O_OTLP__GRAFANA_CLOUD__INSTANCE_ID", "do-not-print")
	t.Setenv("PL2O_OTLP__GRAFANA_CLOUD__TOKEN", "")
	var stdout, stderr bytes.Buffer
	if code := run(t.Context(), []string{"-check-config"}, &stdout, &stderr); code != 1 {
		t.Fatalf("preflight exit = %d, want 1: %s", code, &stderr)
	}
	for _, name := range []string{"PL2O_PHONE__AUTH__PASSWORD", "PL2O_OTLP__ENDPOINT", "PL2O_LENS__CLIENT_SECRET", "PL2O_OTLP__GRAFANA_CLOUD__TOKEN"} {
		if !strings.Contains(stderr.String(), name) {
			t.Errorf("missing setting error does not name %s: %s", name, &stderr)
		}
	}
	if strings.Contains(stderr.String(), "do-not-print") {
		t.Error("missing setting error contains a configured value")
	}
}

func TestHealthcheckFlagExitsZeroWhenHealthyAndNonZeroWhenUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/healthz" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	addr := strings.TrimPrefix(srv.URL, "http://")
	t.Setenv("PL2O_HEALTH__LISTEN", addr)

	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"-healthcheck"}, &stdout, &stderr); code != 0 {
		t.Fatalf("healthy -healthcheck exit code = %d, want 0 (stderr=%s)", code, stderr.String())
	}

	srv.Close()
	stdout.Reset()
	stderr.Reset()
	if code := run(context.Background(), []string{"-healthcheck"}, &stdout, &stderr); code == 0 {
		t.Fatalf("unreachable -healthcheck exit code = 0, want non-zero")
	}
}

func TestHealthcheckRejectsUnhealthyStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	t.Setenv("PL2O_HEALTH__LISTEN", strings.TrimPrefix(srv.URL, "http://"))

	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"-healthcheck"}, &stdout, &stderr); code == 0 {
		t.Fatal("503 /healthz returned exit code 0, want non-zero")
	}
}

func TestHealthcheckRejectsVersionFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"-version", "-healthcheck"}, &stdout, &stderr); code == 0 {
		t.Fatal("combined -version and -healthcheck returned exit code 0, want non-zero")
	}
}

func TestHealthcheckFailsOnUnusedLoopbackPort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	t.Setenv("PL2O_HEALTH__LISTEN", addr)

	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"-healthcheck"}, &stdout, &stderr); code == 0 {
		t.Fatal("closed loopback port returned exit code 0, want non-zero")
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type startupBuffer struct {
	syncBuffer
	cancel context.CancelFunc
}

func (b *startupBuffer) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte(`"msg":"polylens2otel started"`)) {
		b.cancel()
	}
	return b.syncBuffer.Write(p)
}

func TestRuntimeLensTickerPeriods(t *testing.T) {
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
	defer srv.Close()
	t.Setenv("PL2O_LENS__CLIENT_ID", "test")
	t.Setenv("PL2O_LENS__CLIENT_SECRET", t.Name())
	t.Setenv("PL2O_LENS__TOKEN_URL", srv.URL+"/token")
	t.Setenv("PL2O_LENS__GRAPHQL_URL", srv.URL+"/graphql")
	t.Setenv("PL2O_LENS__STREAM__ENABLED", "false")
	t.Setenv("PL2O_PHONE__ENABLED", "false")
	t.Setenv("PL2O_OTLP__ENDPOINT", srv.URL)
	t.Setenv("PL2O_OTLP__PROTOCOL", "http")
	t.Setenv("PL2O_HEALTH__LISTEN", "127.0.0.1:0")
	t.Setenv("PL2O_LOG__FORMAT", "json")
	t.Setenv("PL2O_LOG__LEVEL", "info")
	t.Setenv("PL2O_PROFILING__PYROSCOPE__ENDPOINT", "")

	for _, tc := range []struct {
		name, key, value string
		disabled         bool
	}{
		{name: "devices zero", key: "lens_devices", value: "0s"},
		{name: "active calls negative", key: "lens_active_calls", value: "-1s"},
		{name: "firmware zero", key: "lens_firmware", value: "0s"},
		{name: "CDR negative", key: "lens_cdr", value: "-1s"},
		{name: "defaults"},
		{name: "Lens disabled", key: "lens_devices", value: "0s", disabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.disabled {
				t.Setenv("PL2O_LENS__CLIENT_ID", "")
				t.Setenv("PL2O_LENS__CLIENT_SECRET", "")
			}
			if tc.key != "" {
				t.Setenv("PL2O_COLLECTORS__"+strings.ToUpper(tc.key), tc.value)
			}
			stateDir := filepath.Join(t.TempDir(), "state")
			t.Setenv("PL2O_STATE__DIR", stateDir)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			stderr := &startupBuffer{cancel: cancel}
			code := run(ctx, nil, &bytes.Buffer{}, stderr)
			output := stderr.String()
			if tc.key == "" || tc.disabled {
				if code != 0 || ctx.Err() != context.Canceled {
					t.Fatalf("runtime did not start cleanly (exit %d): %s", code, output)
				}
				return
			}
			if code != 1 || !strings.Contains(output, "validate configuration: collectors."+tc.key) {
				t.Fatalf("want a configuration error naming collectors.%s (exit %d): %s", tc.key, code, output)
			}
			if _, err := os.Stat(stateDir); !os.IsNotExist(err) {
				t.Fatalf("validation did not stop startup before state directory setup: stat error = %v", err)
			}
		})
	}
}

func TestRuntimeHealthEndpointAndProbeLifecycle(t *testing.T) {
	otlpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer otlpSrv.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	healthAddr := ln.Addr().String()
	_ = ln.Close()

	t.Setenv("PL2O_OTLP__ENDPOINT", otlpSrv.URL)
	t.Setenv("PL2O_OTLP__INSECURE", "true")
	t.Setenv("PL2O_PHONE__ENABLED", "false")
	t.Setenv("PL2O_STATE__DIR", t.TempDir())
	t.Setenv("PL2O_HEALTH__LISTEN", healthAddr)

	runCtx, cancelRun := context.WithCancel(context.Background())
	defer cancelRun()

	var runStdout, runStderr syncBuffer
	exitCh := make(chan int, 1)
	go func() {
		exitCh <- run(runCtx, nil, &runStdout, &runStderr)
	}()

	deadline := time.Now().Add(5 * time.Second)
	var probeCode int
	var probeErr bytes.Buffer
	for time.Now().Before(deadline) {
		select {
		case code := <-exitCh:
			t.Fatalf("runtime exited early with code %d, stderr=%s", code, runStderr.String())
		default:
		}
		probeErr.Reset()
		var probeOut bytes.Buffer
		probeCode = run(context.Background(), []string{"-healthcheck"}, &probeOut, &probeErr)
		if probeCode == 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if probeCode != 0 {
		cancelRun()
		<-exitCh
		t.Fatalf("-healthcheck did not return 0 while runtime served /healthz: code=%d stderr=%s runStderr=%s", probeCode, probeErr.String(), runStderr.String())
	}

	resp, err := http.Get("http://" + healthAddr + "/healthz")
	if err != nil {
		cancelRun()
		<-exitCh
		t.Fatalf("GET /healthz: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		cancelRun()
		<-exitCh
		t.Fatalf("GET /healthz status = %d, want 200", resp.StatusCode)
	}

	cancelRun()
	if code := <-exitCh; code != 0 {
		t.Fatalf("runtime exit code on cancellation = %d, stderr=%s", code, runStderr.String())
	}

	var afterOut, afterErr bytes.Buffer
	if code := run(context.Background(), []string{"-healthcheck"}, &afterOut, &afterErr); code == 0 {
		t.Fatal("-healthcheck returned 0 after runtime stopped")
	}
}

type blockingPhoneAPI struct {
	staticPhoneAPI
	once    sync.Once
	started chan struct{}
	release chan struct{}
}

func (b *blockingPhoneAPI) Probe(ctx context.Context) (phoneclient.State, error) {
	b.once.Do(func() { close(b.started) })
	select {
	case <-b.release:
		return phoneclient.StateOK, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func TestRuntimeHealthEndpointRespondsDuringPhoneTargetResolution(t *testing.T) {
	otlpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer otlpSrv.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	healthAddr := ln.Addr().String()
	_ = ln.Close()

	t.Setenv("PL2O_OTLP__ENDPOINT", otlpSrv.URL)
	t.Setenv("PL2O_OTLP__INSECURE", "true")
	t.Setenv("PL2O_PHONE__ENABLED", "true")
	t.Setenv("PL2O_PHONE__AUTH__PASSWORD", "test-phone-password")
	t.Setenv("PL2O_PHONE__TARGETS__482567000001", "phone.example")
	t.Setenv("PL2O_STATE__DIR", t.TempDir())
	t.Setenv("PL2O_HEALTH__LISTEN", healthAddr)

	probeStarted := make(chan struct{})
	releaseProbe := make(chan struct{})
	api := &blockingPhoneAPI{started: probeStarted, release: releaseProbe}

	runCtx, cancelRun := context.WithCancel(context.Background())
	defer cancelRun()
	defer func() {
		select {
		case <-releaseProbe:
		default:
			close(releaseProbe)
		}
	}()

	var runStdout, runStderr syncBuffer
	exitCh := make(chan int, 1)
	go func() {
		exitCh <- runWithPhoneFactory(runCtx, nil, &runStdout, &runStderr, func(phoneclient.Config) (phonetarget.API, error) {
			return api, nil
		})
	}()

	select {
	case <-probeStarted:
	case code := <-exitCh:
		t.Fatalf("runtime exited before phone probe started (code=%d stderr=%s)", code, runStderr.String())
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for phone target resolution to start (stderr=%s)", runStderr.String())
	}

	var probeOut, probeErr bytes.Buffer
	if code := run(context.Background(), []string{"-healthcheck"}, &probeOut, &probeErr); code != 0 {
		t.Fatalf("-healthcheck during phone target resolution exited %d, want 0 (stderr=%s)", code, probeErr.String())
	}

	close(releaseProbe)
	cancelRun()
	if code := <-exitCh; code != 0 {
		t.Fatalf("runtime exit code = %d, stderr=%s", code, runStderr.String())
	}
}

func TestEnsureStateDirCreatesAndProbesDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state")
	if err := ensureStateDir(path); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("write probe was not removed: %#v", entries)
	}
}

func TestLoggerRejectsUnknownFormat(t *testing.T) {
	if _, err := newLogger(config.LogConfig{Level: "info", Format: "xml"}, &bytes.Buffer{}); err == nil {
		t.Fatal("unknown log format accepted")
	}
}

func TestTenantEmitterScopesProcessSignalsAcrossTenants(t *testing.T) {
	recorder := telemetrytest.New()
	emitter := newTenantEmitter(recorder.Emitter(), []string{"tenant-a", "tenant-b", "tenant-a"})
	if err := emitter.Gauge(context.Background(), semconv.BuildInfoName, 1); err != nil {
		t.Fatal(err)
	}
	metrics := recorder.Metrics()
	if len(metrics) != 2 {
		t.Fatalf("metric count = %d, want 2", len(metrics))
	}
	for i, tenant := range []string{"tenant-a", "tenant-b"} {
		if got := metrics[i].Attrs[string(semconv.TenantIDKey)]; got != tenant {
			t.Fatalf("metric %d tenant.id = %q, want %q", i, got, tenant)
		}
	}
}

func TestTenantEmitterExplicitTenantDoesNotFanOut(t *testing.T) {
	recorder := telemetrytest.New()
	emitter := newTenantEmitter(recorder.Emitter(), []string{"tenant-a", "tenant-b"})
	if err := emitter.WithTenant("tenant-device").Gauge(context.Background(), semconv.PolylensDeviceConnectedName, 1); err != nil {
		t.Fatal(err)
	}
	metrics := recorder.Metrics()
	if len(metrics) != 1 || metrics[0].Attrs[string(semconv.TenantIDKey)] != "tenant-device" {
		t.Fatalf("metrics = %#v", metrics)
	}
}

func TestTenantEmitterUpdatesAfterDiscovery(t *testing.T) {
	recorder := telemetrytest.New()
	emitter := newTenantEmitter(recorder.Emitter(), nil)
	if err := emitter.Counter(context.Background(), semconv.AuthTokenRefreshName, 1); err != nil {
		t.Fatal(err)
	}
	emitter.SetTenants([]string{"tenant-a"})
	if err := emitter.LogEvent(context.Background(), semconv.StartupEvent, "started", time.Now()); err != nil {
		t.Fatal(err)
	}
	metrics := recorder.Metrics()
	logs := recorder.Logs()
	if len(metrics) != 1 || metrics[0].Attrs[string(semconv.TenantIDKey)] != discoveryTenantID {
		t.Fatalf("bootstrap metrics = %#v", metrics)
	}
	if len(logs) != 1 || logs[0].Attrs[string(semconv.TenantIDKey)] != "tenant-a" {
		t.Fatalf("startup logs = %#v", logs)
	}
}

func TestStaticPhoneDevicesProvideCertificateIdentityWithoutLens(t *testing.T) {
	devices, tenants, err := staticPhoneDevices(map[string]string{
		"482567000002": "phone-b.example",
		"482567000001": "phone-a.example",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{discoveryTenantID}; !reflect.DeepEqual(tenants, want) {
		t.Fatalf("tenants = %#v, want %#v", tenants, want)
	}
	if len(devices) != 2 {
		t.Fatalf("devices = %d, want 2", len(devices))
	}
	if devices[0].ID != "482567000001" || devices[0].MACAddress != "482567000001" || devices[0].InternalIP != "phone-a.example" || devices[0].TenantID != discoveryTenantID {
		t.Fatalf("first static device = %#v", devices[0])
	}
}

func TestStaticPhoneRuntimeFallsBackWithoutLensCredentials(t *testing.T) {
	cfg := config.Default()
	cfg.Phone.Targets = map[string]string{"482567000001": "phone.example"}
	cfg.Phone.Auth.Password = "configured-password"
	devices, tenants, err := staticPhoneDevices(cfg.Phone.Targets, nil)
	if err != nil {
		t.Fatal(err)
	}
	recorder := telemetrytest.New()
	emitter := newTenantEmitter(recorder.Emitter(), tenants)
	var clientConfig phoneclient.Config
	targets, err := resolvePhoneTargetsWithFactory(context.Background(), &cfg, nil, emitter, slog.New(slog.DiscardHandler), devices, func(got phoneclient.Config) (phonetarget.API, error) {
		clientConfig = got
		return staticPhoneAPI{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 {
		t.Fatalf("targets = %d, want 1", len(targets))
	}
	if clientConfig.DeviceMAC != "482567000001" || clientConfig.Password != "configured-password" {
		t.Fatalf("phone client config = %#v", clientConfig)
	}
	if !recorder.HasMetric(semconv.APIUnexpectedName, map[string]string{string(semconv.DeviceIDKey): "482567000001"}, 1) {
		t.Fatal("missing api.unexpected for unavailable Lens policy source")
	}
}

func TestResolvePhoneTargetsIsolatesInvalidLensAddress(t *testing.T) {
	cfg := config.Default()
	cfg.Phone.Auth.FromLensPolicy = false
	cfg.Phone.Auth.Password = "configured-password"

	var logBuf syncBuffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	recorder := telemetrytest.New()
	emitter := newTenantEmitter(recorder.Emitter(), []string{"tenant-a"})
	devices := []lensclient.Device{
		{TenantID: "tenant-a", ID: "bad-device", InternalIP: "0.0.0.0", MACAddress: "48:25:67:90:8b:01"},
		{TenantID: "tenant-a", ID: "good-device", InternalIP: "192.0.2.20", MACAddress: "48:25:67:90:8b:02"},
	}

	targets, err := resolvePhoneTargetsWithFactory(context.Background(), &cfg, nil, emitter, logger, devices, func(got phoneclient.Config) (phonetarget.API, error) {
		if got.BaseURL != "https://192.0.2.20" {
			t.Errorf("contacted %q, want the valid device address", got.BaseURL)
		}
		return staticPhoneAPI{}, nil
	})
	if err != nil {
		t.Fatalf("resolvePhoneTargetsWithFactory() error = %v; want invalid Lens device isolated", err)
	}
	if len(targets) != 1 || targets[0].Device.ID != "good-device" {
		t.Fatalf("targets = %#v, want single valid target good-device", targets)
	}
	if !strings.Contains(logBuf.String(), `"device_id":"bad-device"`) {
		t.Fatalf("expected warning log for bad-device, got %s", logBuf.String())
	}
	if !recorder.HasMetric(semconv.APIUnexpectedName, map[string]string{string(semconv.DeviceIDKey): "bad-device"}, 1) {
		t.Fatal("missing api.unexpected metric for invalid Lens device")
	}
}

func TestResolvePhoneTargetsFailsFastOnInvalidStaticTarget(t *testing.T) {
	cfg := config.Default()
	cfg.Phone.Auth.FromLensPolicy = false
	cfg.Phone.Auth.Password = "configured-password"
	cfg.Phone.Targets = map[string]string{"482567908b01": "0.0.0.0"}

	devices, tenants, err := staticPhoneDevices(cfg.Phone.Targets, nil)
	if err != nil {
		t.Fatal(err)
	}
	recorder := telemetrytest.New()
	emitter := newTenantEmitter(recorder.Emitter(), tenants)
	_, err = resolvePhoneTargetsWithFactory(context.Background(), &cfg, nil, emitter, slog.New(slog.DiscardHandler), devices, func(phoneclient.Config) (phonetarget.API, error) {
		return staticPhoneAPI{}, nil
	})
	if err == nil {
		t.Fatal("resolvePhoneTargetsWithFactory() succeeded for static target 0.0.0.0; want error")
	}
}

func TestStartupFailsFastForInvalidStaticTargetAddress(t *testing.T) {
	t.Setenv("PL2O_OTLP__ENDPOINT", "http://127.0.0.1:4318")
	t.Setenv("PL2O_PHONE__ENABLED", "true")
	t.Setenv("PL2O_PHONE__AUTH__PASSWORD", "configured-password")
	t.Setenv("PL2O_PHONE__TARGETS__482567000001", "0.0.0.0")
	t.Setenv("PL2O_STATE__DIR", t.TempDir())

	var stderr bytes.Buffer
	code := runWithPhoneFactory(context.Background(), nil, io.Discard, &stderr, func(phoneclient.Config) (phonetarget.API, error) {
		t.Fatal("unexpected phone client creation for invalid static target")
		return nil, nil
	})
	if code != 1 {
		t.Fatalf("exit code = %d, want 1; stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "validate configuration:") {
		t.Fatalf("stderr = %q, want validate configuration error", stderr.String())
	}
}

type staticPhoneAPI struct{}

func (staticPhoneAPI) Probe(context.Context) (phoneclient.State, error) {
	return phoneclient.StateOK, nil
}
func (staticPhoneAPI) NetworkStats(context.Context) (phoneclient.NetworkStats, error) {
	return phoneclient.NetworkStats{}, nil
}
func (staticPhoneAPI) NetworkInfo(context.Context) (phoneclient.NetworkInfo, error) {
	return phoneclient.NetworkInfo{}, nil
}
func (staticPhoneAPI) CallLogs(context.Context) (phoneclient.CallLogs, error) {
	return phoneclient.CallLogs{}, nil
}
func (staticPhoneAPI) LineInfo(context.Context) ([]phoneclient.Line, error) { return nil, nil }
func (staticPhoneAPI) ConfigGet(context.Context, []string) (map[string]phoneclient.ConfigParam, []string, error) {
	return nil, nil, nil
}

var _ phonetarget.API = staticPhoneAPI{}
