package telemetry

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	metricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

const (
	testHeaderName  = "x-example-header"
	testHeaderValue = "synthetic-value"
)

func TestOTLPEnvironmentHeaderDiagnostics(t *testing.T) {
	// Capture the SDK's own stderr as well as provider errors, with only test settings.
	if os.Getenv("TEST_OTLP_DIAGNOSTICS") != "1" {
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestOTLPEnvironmentHeaderDiagnostics$")
		cmd.Env = []string{"TEST_OTLP_DIAGNOSTICS=1"}
		out, err := cmd.CombinedOutput()
		if strings.Contains(string(out), testHeaderValue) {
			t.Fatal("expected setting-only diagnostics")
		}
		if err != nil {
			t.Fatalf("provider checks: %v: %s", err, out)
		}
		return
	}

	for _, protocol := range []string{"http", "grpc"} {
		for _, prefix := range []string{"", "METRICS_", "LOGS_", "TRACES_"} {
			key := "OTEL_EXPORTER_OTLP_" + prefix + "HEADERS"
			t.Run(protocol+"/"+key, func(t *testing.T) {
				for _, input := range []string{testHeaderValue, testHeaderValue + " key=x", "x=" + testHeaderValue + "%zz"} {
					t.Setenv(key, input)
					p, err := NewProviders(t.Context(), ProviderOptions{Protocol: protocol, Endpoint: "http://127.0.0.1:1"})
					if p != nil {
						ctx, cancel := context.WithCancel(t.Context())
						cancel()
						_ = p.Shutdown(ctx)
					}
					if err == nil || !strings.Contains(err.Error(), key) || strings.Contains(err.Error(), testHeaderValue) {
						t.Errorf("expected a diagnostic identifying only %s", key)
					}
				}
			})
		}
	}
}

func TestOTLPEnvironmentHeadersHTTP(t *testing.T) {
	for _, redirect := range []bool{false, true} {
		name := "general headers"
		if redirect {
			name = "signal headers block redirects"
		}
		t.Run(name, func(t *testing.T) {
			t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "")
			for _, signal := range []string{"METRICS", "LOGS", "TRACES"} {
				value := ""
				if redirect {
					value = testHeaderName + "=" + testHeaderValue
				}
				t.Setenv("OTEL_EXPORTER_OTLP_"+signal+"_HEADERS", value)
			}
			if !redirect {
				t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", testHeaderName+"="+testHeaderValue)
			}

			var redirected atomic.Int32
			other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				redirected.Add(1)
			}))
			t.Cleanup(other.Close)
			var received sync.Map
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				received.Store(r.URL.Path, r.Header.Get(testHeaderName))
				if redirect {
					http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
				}
			}))
			server.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert, MinVersion: tls.VersionTLS12}
			server.StartTLS()
			t.Cleanup(server.Close)
			setOTLPTLSFiles(t, server.TLS.Certificates[0])

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			p, err := NewProviders(ctx, ProviderOptions{Endpoint: server.URL, ServiceName: "polylens2otel", Interval: time.Hour})
			if err != nil {
				t.Fatal(err)
			}
			if err := p.Emitter.Gauge(ctx, "test.value", 1); err != nil {
				t.Error(err)
			}
			if err := p.Emitter.LogEvent(ctx, "test.event", "body", time.Now()); err != nil {
				t.Error(err)
			}
			_, end := p.Emitter.StartSpan(ctx, "test.span")
			end(nil)
			if err := p.Shutdown(ctx); err != nil && !redirect {
				t.Error(err)
			}

			for _, path := range []string{"/v1/metrics", "/v1/logs", "/v1/traces"} {
				if got, _ := received.Load(path); got != testHeaderValue {
					t.Errorf("%s: OTLP environment header not received with expected value", path)
				}
			}
			if n := redirected.Load(); n != 0 {
				t.Errorf("requests to the redirect target = %d, want 0", n)
			}
		})
	}
}

// The receiver requires a client certificate. Reuse its test-only pair so the
// handshake checks both the CA and the presence of the configured client pair.
func setOTLPTLSFiles(t *testing.T, cert tls.Certificate) {
	t.Helper()
	dir := t.TempDir()
	key, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	certPath, keyPath := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OTEL_EXPORTER_OTLP_CERTIFICATE", certPath)
	t.Setenv("OTEL_EXPORTER_OTLP_CLIENT_CERTIFICATE", certPath)
	t.Setenv("OTEL_EXPORTER_OTLP_CLIENT_KEY", keyPath)
	for _, signal := range []string{"METRICS", "LOGS", "TRACES"} {
		for _, setting := range []string{"CERTIFICATE", "CLIENT_CERTIFICATE", "CLIENT_KEY"} {
			t.Setenv("OTEL_EXPORTER_OTLP_"+signal+"_"+setting, "")
		}
	}
}

type otlpMetricsReceiver struct {
	metricspb.UnimplementedMetricsServiceServer
	received chan []string
}

func (r *otlpMetricsReceiver) Export(ctx context.Context, _ *metricspb.ExportMetricsServiceRequest) (*metricspb.ExportMetricsServiceResponse, error) {
	select {
	case r.received <- metadata.ValueFromIncomingContext(ctx, testHeaderName):
	default:
	}
	return &metricspb.ExportMetricsServiceResponse{}, nil
}

func TestOTLPEnvironmentHeadersGRPC(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", testHeaderName+"="+testHeaderValue)
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_HEADERS", "")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	t.Cleanup(server.Stop)
	receiver := &otlpMetricsReceiver{received: make(chan []string, 1)}
	metricspb.RegisterMetricsServiceServer(server, receiver)
	go func() { _ = server.Serve(listener) }()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p, err := NewProviders(ctx, ProviderOptions{Endpoint: listener.Addr().String(), Protocol: "grpc", Insecure: true, ServiceName: "polylens2otel", Interval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Emitter.Gauge(ctx, "test.value", 1); err != nil {
		t.Error(err)
	}
	if err := p.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case values := <-receiver.received:
		if !slices.Equal(values, []string{testHeaderValue}) {
			t.Error("gRPC receiver did not get OTLP environment header with expected value")
		}
	default:
		t.Fatal("gRPC receiver got no metrics request")
	}
}
