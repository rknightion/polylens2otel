package lensstream

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rknightion/polylens2otel/internal/telemetrytest"
)

func TestHandshakeRedirectIsNotFollowed(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		elsewhere.Add(1)
	}))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/elsewhere", http.StatusTemporaryRedirect)
	}))
	defer server.Close()

	stream := New(Config{URL: server.URL, Token: "test-token", DeviceIDs: []string{"device"}, AckTimeout: time.Second, Emitter: telemetrytest.New()})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := stream.session(ctx); err == nil {
		t.Error("session() = nil, want a handshake error")
	}
	if got := elsewhere.Load(); got != 0 {
		t.Errorf("requests to the redirect target = %d, want 0", got)
	}
}
