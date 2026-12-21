package telemetry

import (
	"context"
	"testing"
	"time"
)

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
