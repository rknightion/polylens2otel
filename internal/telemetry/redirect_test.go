package telemetry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestHTTPExportWithCredentialsDoesNotFollowRedirects(t *testing.T) {
	var received, elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		elsewhere.Add(1)
	}))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Add(1)
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer server.Close()

	p, err := NewProviders(context.Background(), ProviderOptions{Endpoint: server.URL, InstanceID: "1", Token: "secret", Insecure: true, ServiceName: "polylens2otel", Interval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := p.Emitter.Gauge(ctx, "test.value", 1); err != nil {
		t.Fatal(err)
	}
	if err := p.Emitter.LogEvent(ctx, "test.event", "body", time.Now()); err != nil {
		t.Fatal(err)
	}
	_, end := p.Emitter.StartSpan(ctx, "test.span")
	end(nil)
	_ = p.Shutdown(ctx) // the redirect is reported as an export failure

	if got := received.Load(); got != 3 {
		t.Errorf("requests to the configured endpoint = %d, want 3", got)
	}
	if got := elsewhere.Load(); got != 0 {
		t.Errorf("requests to the redirect target = %d, want 0", got)
	}
}
