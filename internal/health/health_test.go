package health

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rknightion/polylens2otel/internal/config"
)

func TestHandlerRedactsAndProbes(t *testing.T) {
	c := config.Default()
	c.Lens.ClientSecret = "lens-test-secret"
	c.Phone.Auth.Password = "phone-test-secret"
	c.OTLP.GrafanaCloud.Token = "grafana-test-secret"
	c.Profiling.Pyroscope.BasicAuthPassword = "pyroscope-test-secret"
	s := httptest.NewServer(Handler(&c))
	defer s.Close()

	if err := Probe(context.Background(), s.URL); err != nil {
		t.Fatal(err)
	}
	r, err := http.Get(s.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", r.StatusCode)
	}
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"lens-test-secret", "phone-test-secret", "grafana-test-secret", "pyroscope-test-secret"} {
		if strings.Contains(string(b), secret) {
			t.Fatalf("leaked %s", secret)
		}
	}
	if strings.Contains(string(b), "config") {
		t.Fatal("health response exposed configuration")
	}
}

func TestHandlerNilConfigUnavailable(t *testing.T) {
	s := httptest.NewServer(Handler(nil))
	defer s.Close()
	if err := Probe(context.Background(), s.URL); err == nil {
		t.Fatal("expected nil config probe to fail")
	}
}

func TestProbeRejectsWrongPathAndFailure(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad", http.StatusServiceUnavailable)
	}))
	defer s.Close()
	if err := Probe(context.Background(), s.URL); err == nil {
		t.Fatal("expected failure")
	}
	if err := Probe(context.Background(), "https://example.com/other"); err == nil {
		t.Fatal("expected invalid target")
	}
	if err := ProbeListen(context.Background(), "0.0.0.0:9464"); err == nil {
		t.Fatal("expected ProbeListen to reject non-loopback address")
	}
}

func TestListenRejectsNonLoopback(t *testing.T) {
	c := config.Default()
	c.Health.Listen = "0.0.0.0:0"
	if _, err := Listen(&c); err == nil {
		t.Fatal("accepted non-loopback listener")
	}
}

func TestServeListenerBindsLoopbackAndShutsDown(t *testing.T) {
	c := config.Default()
	c.Health.Listen = "127.0.0.1:0"
	ln, err := Listen(&c)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- ServeListener(ctx, ln, &c)
	}()

	addr := ln.Addr().String()
	if err := ProbeListen(context.Background(), addr); err != nil {
		cancel()
		t.Fatalf("ProbeListen(%q) failed while serving: %v", addr, err)
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("ServeListener returned error on shutdown: %v", err)
	}
	if err := ProbeListen(context.Background(), addr); err == nil {
		t.Fatalf("ProbeListen(%q) succeeded after shutdown", addr)
	}
}
