package phoneclient

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const testMAC = "48:25:67:90:8b:97"

func TestDeskieFixtureReadsUseDigestAndDecode(t *testing.T) {
	fixtures := map[string]string{
		"/api/v1/mgmt/device/info":   "deskie_device_info.json",
		"/api/v1/mgmt/lineInfo":      "deskie_line_info.json",
		"/api/v1/mgmt/network/stats": "deskie_network_stats.json",
		"/api/v1/mgmt/network/info":  "deskie_network_info.json",
		"/api/v1/mgmt/callLogs":      "deskie_call_logs.json",
		"/api/v1/mgmt/config/get":    "deskie_config_get.json",
	}
	var mu sync.Mutex
	authenticated := make(map[string]int, len(fixtures))
	server, requests := digestServer(t, testMAC, func(w http.ResponseWriter, r *http.Request) {
		name, ok := fixtures[r.URL.Path]
		if !ok {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		mu.Lock()
		authenticated[r.URL.Path]++
		mu.Unlock()
		if r.URL.Path == "/api/v1/mgmt/config/get" {
			if r.Method != http.MethodPost {
				t.Fatalf("config/get method = %s, want POST", r.Method)
			}
			var payload struct {
				Data []string `json:"data"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			if strings.Join(payload.Data, ",") != "reg.1.address,softkey.1.enable" {
				t.Fatalf("config/get parameters = %#v", payload.Data)
			}
		} else if r.Method != http.MethodGet {
			t.Fatalf("read method = %s, want GET", r.Method)
		}
		writeFixture(t, w, name)
	})
	defer server.Close()

	client := newTestClient(server.URL, testMAC)
	ctx := context.Background()
	if state, err := client.Probe(ctx); err != nil || state != StateOK {
		t.Fatalf("Probe() = %q, %v; want ok, nil", state, err)
	}
	lines, err := client.LineInfo(ctx)
	if err != nil || len(lines) != 1 || lines[0].SIPAddress != "EdgeE350" || lines[0].RegistrationStatus != "unregistered" {
		t.Fatalf("LineInfo() = %#v, %v", lines, err)
	}
	stats, err := client.NetworkStats(ctx)
	if err != nil || stats.RxPackets != "174384" || stats.TxPackets != "3624" {
		t.Fatalf("NetworkStats() = %#v, %v", stats, err)
	}
	if _, err := client.NetworkInfo(ctx); err != nil {
		t.Fatalf("NetworkInfo(): %v", err)
	}
	if logs, err := client.CallLogs(ctx); err != nil || len(logs.Missed) != 0 {
		t.Fatalf("CallLogs() = %#v, %v", logs, err)
	}
	params, invalid, err := client.ConfigGet(ctx, []string{"reg.1.address", "softkey.1.enable"})
	if err != nil || params["softkey.1.enable"].Value != "0" || len(invalid) != 0 {
		t.Fatalf("ConfigGet() = %#v, %#v, %v", params, invalid, err)
	}
	server.Close() // Wait for handlers before reading their request counts.
	if got, want := *requests, 2*len(fixtures); got != want {
		t.Fatalf("requests = %d, want %d (one challenge and one authenticated request per endpoint)", got, want)
	}
	for path := range fixtures {
		if got := authenticated[path]; got != 1 {
			t.Errorf("authenticated requests to %s = %d, want 1", path, got)
		}
	}
}

func TestExtraFixtureClassifiesUnauthenticated404AsAPIDisabled(t *testing.T) {
	server, requests := tlsServer(t, testMAC, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Fatal("credential authorization sent before API-disabled classification")
		}
		writeFixture(t, w, "extra_404.txt")
	})
	defer server.Close()

	state, err := newTestClient(server.URL, testMAC).Probe(context.Background())
	if err != nil || state != StateAPIDisabled {
		t.Fatalf("Probe() = %q, %v; want api_disabled, nil", state, err)
	}
	if got := *requests; got != 1 {
		t.Fatalf("requests = %d, want one unauthenticated probe", got)
	}
}

func TestProbeClassifiesDigest401AsAuthFailed(t *testing.T) {
	server, _ := tlsServer(t, testMAC, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Digest realm="phone", nonce="nonce", qop="auth", algorithm=MD5`)
		w.WriteHeader(http.StatusUnauthorized)
	})
	defer server.Close()

	state, err := newTestClient(server.URL, testMAC).Probe(context.Background())
	if err != nil || state != StateAuthFailed {
		t.Fatalf("Probe() = %q, %v; want auth_failed, nil", state, err)
	}
}

func TestDigestChallengeFallback(t *testing.T) {
	for _, tc := range []struct {
		name           string
		firstChallenge string
		probe          bool
		wantRequests   int
		wantState      State
	}{
		{name: "probe refreshes an unsupported challenge", firstChallenge: `Basic realm="phone"`, probe: true, wantRequests: 3, wantState: StateOK},
		{name: "probe refuses a missing challenge", probe: true, wantRequests: 1, wantState: StateAuthFailed},
		{name: "management read refreshes a missing challenge", wantRequests: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const freshChallenge = `Digest realm="phone", nonce="fresh-nonce", qop="auth", algorithm=MD5`
			var step atomic.Int32
			server, _ := tlsServer(t, testMAC, func(w http.ResponseWriter, r *http.Request) {
				request := step.Add(1)
				auth := r.Header.Get("Authorization")
				if request <= 2 && auth != "" {
					t.Error("authorization sent before a supported challenge")
				}
				switch request {
				case 1:
					if tc.firstChallenge != "" {
						w.Header().Set("WWW-Authenticate", tc.firstChallenge)
					}
					w.WriteHeader(http.StatusUnauthorized)
				case 2:
					w.Header().Set("WWW-Authenticate", freshChallenge)
					w.WriteHeader(http.StatusUnauthorized)
				default:
					if !strings.HasPrefix(auth, "Digest ") || !strings.Contains(auth, `nonce="fresh-nonce"`) {
						t.Error("authenticated request did not answer the refreshed challenge")
					}
					_, _ = w.Write([]byte(`{"data":[]}`))
				}
			})
			defer server.Close()

			client := newTestClient(server.URL, testMAC)
			if tc.probe {
				if state, err := client.Probe(t.Context()); err != nil || state != tc.wantState {
					t.Errorf("Probe() = %q, %v; want %q, nil", state, err, tc.wantState)
				}
			} else if _, err := client.LineInfo(t.Context()); err != nil {
				t.Errorf("LineInfo() error = %v", err)
			}
			if got := int(step.Load()); got != tc.wantRequests {
				t.Errorf("requests = %d, want %d", got, tc.wantRequests)
			}
		})
	}
}

func TestManagementURLEscapesAndRefusesTraversal(t *testing.T) {
	client := newTestClient("https://phone.example", testMAC)
	for endpoint, want := range map[string]string{
		"device/info": "https://phone.example/api/v1/mgmt/device/info",
		"config/get":  "https://phone.example/api/v1/mgmt/config/get",
		"callLogs":    "https://phone.example/api/v1/mgmt/callLogs",
		"a b?c":       "https://phone.example/api/v1/mgmt/a%20b%3Fc",
	} {
		got, err := client.managementURL(endpoint)
		if err != nil || got.String() != want {
			t.Errorf("managementURL(%q) = %v, %v; want %s", endpoint, got, err, want)
		}
	}
	for _, endpoint := range []string{"../admin", "device/../../x", "./device", "", "device//info", "device/"} {
		if got, err := client.managementURL(endpoint); err == nil {
			t.Errorf("managementURL(%q) = %v; want error", endpoint, got)
		}
	}
}

func TestCertificateMismatchPreventsCredentialTransmission(t *testing.T) {
	server, requests := digestServer(t, "482567000000", func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("HTTP request reached server after certificate identity mismatch")
	})
	defer server.Close()

	state, err := newTestClient(server.URL, testMAC).Probe(context.Background())
	if err == nil || state != StateUnreachable {
		t.Fatalf("Probe() = %q, %v; want unreachable identity error", state, err)
	}
	if strings.Contains(err.Error(), "test-password") {
		t.Fatalf("error exposes password: %v", err)
	}
	if got := *requests; got != 0 {
		t.Fatalf("requests = %d, want no HTTP request", got)
	}
}

func TestNewValidatesBaseURLBeforeConnecting(t *testing.T) {
	t.Parallel()

	for _, valid := range []string{
		"https://192.0.2.10",
		"https://192.0.2.10:8443",
		"https://127.0.0.1:8443",
		"https://[2001:db8::1]",
		"https://[2001:db8::1]:8443",
		"https://phone.example",
		"https://phone.example/",
		"HTTPS://phone.example",
	} {
		client, err := New(Config{BaseURL: valid, DeviceMAC: testMAC, Timeout: time.Second})
		if err != nil {
			t.Errorf("New(%q) error = %v; want valid client", valid, err)
			continue
		}
		got, err := client.managementURL("device/info")
		if err != nil {
			t.Errorf("New(%q).managementURL() error = %v", valid, err)
			continue
		}
		if !strings.HasPrefix(got.String(), "https://") || !strings.HasSuffix(got.String(), "/api/v1/mgmt/device/info") {
			t.Errorf("New(%q).managementURL() = %q, want https://.../api/v1/mgmt/device/info", valid, got.String())
		}
	}

	for _, invalid := range []string{
		"",
		"   ",
		"192.0.2.10",
		"http://192.0.2.10",
		"ftp://192.0.2.10",
		"file:///etc/passwd",
		"https://user@192.0.2.10",
		"https://192.0.2.10@phone.example",
		"https://192.0.2.10/extra",
		"https://192.0.2.10?x=1",
		"https://192.0.2.10?",
		"https://192.0.2.10#frag",
		"https://192.0.2.10#",
		"https://:443",
		"https://192.0.2.10:",
		"https://192.0.2.10:0",
		"https://192.0.2.10:65536",
		"https://999.999.999.999",
		"https://-bad.example",
		"https://bad_host.example",
		"https://[192.0.2.10]",
		"https://[::1]:",
		"https://0.0.0.0",
		"https://[::]",
		"https://169.254.169.254",
		"https://[::ffff:169.254.169.254]",
		"https://224.0.0.1",
		"https://255.255.255.255",
		"https://[fe80::1]",
		"https://192.0.2.10\r\n",
		"https://phone.example /a",
	} {
		if _, err := New(Config{BaseURL: invalid, DeviceMAC: testMAC, Timeout: time.Second}); err == nil {
			t.Errorf("New(%q) succeeded; want error", invalid)
		}
	}
}

func newTestClient(baseURL, mac string) *Client {
	testClient, err := New(Config{BaseURL: baseURL, DeviceMAC: mac, Username: "Polycom", Password: "test-password", Timeout: time.Second})
	if err != nil {
		panic(err)
	}
	return testClient
}

func digestServer(t *testing.T, cn string, handler http.HandlerFunc) (*httptest.Server, *int) {
	return tlsServer(t, cn, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			w.Header().Set("WWW-Authenticate", `Digest realm="phone", nonce="nonce", qop="auth", algorithm=MD5`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Digest ") || !strings.Contains(r.Header.Get("Authorization"), `username="Polycom"`) {
			t.Fatalf("unexpected authorization: %q", r.Header.Get("Authorization"))
		}
		handler(w, r)
	})
}

func tlsServer(t *testing.T, cn string, handler http.HandlerFunc) (*httptest.Server, *int) {
	t.Helper()
	cert := certificate(t, cn)
	requests := 0
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		handler(w, r)
	}))
	server.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	server.StartTLS()
	return server, &requests
}

func certificate(t *testing.T, cn string) tls.Certificate {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: cn}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func writeFixture(t *testing.T, w http.ResponseWriter, name string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(name, "extra_") {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(strings.SplitN(string(b), "\n\n", 2)[1]))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}
