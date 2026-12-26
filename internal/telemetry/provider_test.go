package telemetry

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// exportOneMetric sends one gauge through NewProviders to a fake OTLP server
// and returns the headers and body of the metrics request it received.
func exportOneMetric(t *testing.T, o ProviderOptions) (http.Header, []byte) {
	t.Helper()
	type req struct {
		h http.Header
		b []byte
	}
	got := make(chan req, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.URL.Path == "/v1/metrics" {
			got <- req{r.Header.Clone(), b}
		}
	}))
	defer server.Close()
	o.Endpoint = server.URL // an http:// URL, with insecure left unset
	o.Protocol = "http"
	o.ServiceName = "polylens2otel"
	o.Interval = time.Hour
	p, err := NewProviders(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := p.Emitter.Gauge(ctx, "test.value", 1); err != nil {
		t.Fatal(err)
	}
	if err := p.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-got:
		return r.h, r.b
	default:
		t.Fatal("fake server received no metrics request")
		return nil, nil
	}
}

func TestPlainHTTPEndpointSendsNoAuthorizationHeader(t *testing.T) {
	h, _ := exportOneMetric(t, ProviderOptions{})
	if v := h.Get("Authorization"); v != "" {
		t.Fatalf("unexpected Authorization header %q", v)
	}
}

func TestGRPCHTTPSchemeEndpointIsAcceptedAsPlaintext(t *testing.T) {
	p, err := NewProviders(context.Background(), ProviderOptions{Endpoint: "http://127.0.0.1:4317", Protocol: "grpc", ServiceName: "polylens2otel", Interval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = p.Shutdown(ctx)
}

func TestGrafanaCloudCredentialsSendBasicAuthorization(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "authorization=unused,x-example-header=unused")
	h, _ := exportOneMetric(t, ProviderOptions{InstanceID: "1", Token: "secret"})
	if v := h.Get("Authorization"); v != "Basic MTpzZWNyZXQ=" {
		t.Fatalf("Authorization = %q", v)
	}
	if h.Get("x-example-header") != "" {
		t.Fatal("environment header sent with Grafana credentials")
	}
}

func TestResourceAttributesFromEnvironment(t *testing.T) {
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "host.name=camden-fixture,service.name=hijack")
	_, body := exportOneMetric(t, ProviderOptions{})
	if !bytes.Contains(body, []byte("camden-fixture")) {
		t.Fatal("host.name from OTEL_RESOURCE_ATTRIBUTES missing from exported resource")
	}
	if bytes.Contains(body, []byte("hijack")) {
		t.Fatal("environment overrode service.name")
	}
}
