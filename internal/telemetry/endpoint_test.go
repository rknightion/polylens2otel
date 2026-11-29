package telemetry

import "testing"

func TestNormaliseGRPCEndpoint(t *testing.T) {
	tests := []struct {
		name         string
		endpoint     string
		insecure     bool
		want         string
		wantInsecure bool
		wantErr      bool
	}{
		{"host and port unchanged", "collector.example:4317", false, "collector.example:4317", false, false},
		{"host and port keeps insecure", "collector.example:4317", true, "collector.example:4317", true, false},
		{"dns target unchanged", "dns:///collector.example:4317", false, "dns:///collector.example:4317", false, false},
		{"unix target unchanged", "unix:///tmp/collector.sock", false, "unix:///tmp/collector.sock", false, false},
		{"http becomes host and plaintext", "http://collector.example:4317", false, "collector.example:4317", true, false},
		{"https becomes host and stays secure", "https://collector.example:4317", false, "collector.example:4317", false, false},
		{"https keeps explicit insecure", "https://collector.example:4317", true, "collector.example:4317", true, false},
		{"http without host is rejected", "http:///", false, "", false, true},
		{"https without host is rejected", "https:///path", false, "", false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, insecure, err := normaliseGRPCEndpoint(tc.endpoint, tc.insecure)
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tc.wantErr)
			}
			if got != tc.want || insecure != tc.wantInsecure {
				t.Fatalf("got (%q, %v), want (%q, %v)", got, insecure, tc.want, tc.wantInsecure)
			}
		})
	}
}
