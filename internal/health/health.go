package health

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/rknightion/polylens2otel/internal/config"
)

// Handler serves a loopback health endpoint without exposing configuration.
func Handler(c *config.Config) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if c == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"status":"unavailable"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(struct {
			Status string `json:"status"`
		}{"ok"})
	})
	return mux
}

// Listen binds the configured loopback address, rejecting non-loopback hosts even if config validation was skipped.
func Listen(c *config.Config) (net.Listener, error) {
	if c == nil {
		return nil, errors.New("nil health config")
	}
	if err := config.ValidateLoopbackListen(c.Health.Listen); err != nil {
		return nil, err
	}
	return net.Listen("tcp", c.Health.Listen)
}

// ServeListener serves /healthz on l until ctx is cancelled, then shuts down gracefully.
func ServeListener(ctx context.Context, l net.Listener, c *config.Config) error {
	srv := &http.Server{Handler: Handler(c), ReadHeaderTimeout: 5 * time.Second}
	done := make(chan struct{})
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		select {
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			_ = srv.Shutdown(shutdown)
		case <-done:
		}
	}()
	err := srv.Serve(l)
	close(done)
	<-shutdownDone
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Serve binds the configured loopback health listener and serves until ctx is cancelled.
func Serve(ctx context.Context, c *config.Config) error {
	l, err := Listen(c)
	if err != nil {
		return err
	}
	return ServeListener(ctx, l, c)
}

// Probe checks GET <baseURL>/healthz and returns nil only on HTTP 200.
func Probe(ctx context.Context, baseURL string) error {
	if strings.TrimRight(baseURL, "/") != baseURL || strings.Contains(baseURL, "/healthz") || !strings.HasPrefix(baseURL, "http://") {
		return errors.New("health probe requires an http base URL")
	}
	client := &http.Client{Timeout: 3 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/healthz", nil)
	if err != nil {
		return err
	}
	r, err := client.Do(req) //nolint:gosec // Probe targets a validated loopback base URL.
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return fmt.Errorf("health probe returned %s", r.Status)
	}
	return nil
}

// ProbeListen checks GET /healthz on a loopback host:port listen address.
func ProbeListen(ctx context.Context, listen string) error {
	if err := config.ValidateLoopbackListen(listen); err != nil {
		return err
	}
	return Probe(ctx, "http://"+listen)
}
