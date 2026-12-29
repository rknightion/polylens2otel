package telemetry

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestHTTPProviderRequiresExplicitInsecure(t *testing.T) {
	for _, prefix := range []string{"", "METRICS_", "LOGS_", "TRACES_"} {
		t.Setenv("OTEL_EXPORTER_OTLP_"+prefix+"HEADERS", "")
	}
	for _, tc := range []struct {
		name, protocol, endpoint string
	}{
		{"explicit protocol", "http", "http://127.0.0.1:1"},
		{"default protocol", "", "HTTP://127.0.0.1:1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := NewProviders(t.Context(), ProviderOptions{
				Endpoint: tc.endpoint, Protocol: tc.protocol, InstanceID: "1", Token: "secret", Interval: time.Hour,
			})
			if p != nil {
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				_ = p.Shutdown(ctx)
				t.Fatal("NewProviders returned providers without the required opt-in")
			}
			if err == nil || !strings.Contains(err.Error(), "otlp.insecure=true") {
				t.Fatalf("expected a diagnostic requiring otlp.insecure=true, got %v", err)
			}
		})
	}
}

func TestGRPCPlaintextWithCredentialsNeedsInsecure(t *testing.T) {
	tests := []struct {
		name     string
		endpoint string
		insecure bool
		wantErr  bool
	}{
		{"http URL", "http://127.0.0.1:4317", false, true},
		{"http URL with insecure", "http://127.0.0.1:4317", true, false},
		{"https URL", "https://127.0.0.1:4317", false, false},
		{"host and port", "127.0.0.1:4317", false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, err := NewProviders(context.Background(), ProviderOptions{Endpoint: tc.endpoint, Protocol: "grpc", Insecure: tc.insecure, InstanceID: "1", Token: "secret", ServiceName: "polylens2otel", Interval: time.Hour})
			if (err != nil) != tc.wantErr {
				t.Errorf("NewProviders() error = %v, wantErr %v", err, tc.wantErr)
			}
			if p != nil {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				_ = p.Shutdown(ctx)
			}
		})
	}
}
