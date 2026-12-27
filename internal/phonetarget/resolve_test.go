package phonetarget_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	lognoop "go.opentelemetry.io/otel/log/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/rknightion/polylens2otel/internal/lensclient"
	"github.com/rknightion/polylens2otel/internal/phoneclient"
	"github.com/rknightion/polylens2otel/internal/phonetarget"
	"github.com/rknightion/polylens2otel/internal/telemetry"
	"github.com/rknightion/polylens2otel/internal/telemetry/semconv"
	"github.com/rknightion/polylens2otel/internal/telemetrytest"
)

func TestStaticTargetOverridesLensInternalIP(t *testing.T) {
	var contacted string
	resolver, err := phonetarget.New(phonetarget.Config{
		Targets:  map[string]string{"extra": "192.0.2.175"},
		Username: "Polycom",
		Password: phonetarget.NewSecret("configured-password-canary"),
		NewClient: func(cfg phoneclient.Config) (phonetarget.API, error) {
			contacted = cfg.BaseURL
			return stubPhone{state: phoneclient.StateOK}, nil
		},
	}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	targets, err := resolver.Resolve(context.Background(), []lensclient.Device{{
		ID:         "extra",
		InternalIP: "192.0.2.173",
		MACAddress: "48:25:67:90:8b:97",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if contacted != "https://192.0.2.175" {
		t.Fatalf("contacted %q, want static target %q", contacted, "https://192.0.2.175")
	}
	if len(targets) != 1 || targets[0].Address != "192.0.2.175" {
		t.Fatalf("targets = %#v, want the static target", targets)
	}
}

func TestPhoneHTTPDeviceMetricIdentity(t *testing.T) {
	for _, fixture := range []struct {
		name string
		site *lensclient.Site
	}{
		{name: "with_site", site: &lensclient.Site{Name: "Test site"}},
		{name: "without_site"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			ctx := t.Context()
			device := lensclient.Device{
				TenantID: "test-tenant", ID: "test-handset", Name: "Test handset",
				MACAddress: "02:00:00:00:00:01", HardwareModel: "Test model", Site: fixture.site,
			}
			identity := telemetry.Device{
				ID: device.ID, Name: device.Name, MAC: device.MACAddress, Model: device.HardwareModel,
			}
			want := map[string]string{
				string(semconv.TenantIDKey):    device.TenantID,
				string(semconv.DeviceIDKey):    identity.ID,
				string(semconv.DeviceNameKey):  identity.Name,
				string(semconv.DeviceMACKey):   identity.MAC,
				string(semconv.DeviceModelKey): identity.Model,
				string(semconv.SourceKey):      "phone",
			}
			if fixture.site != nil {
				identity.Site = fixture.site.Name
				want[string(semconv.SiteNameKey)] = fixture.site.Name
			}

			reader := sdkmetric.NewManualReader()
			provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
			t.Cleanup(func() {
				if err := provider.Shutdown(context.Background()); err != nil {
					t.Errorf("shutdown meter provider: %v", err)
				}
			})
			production := telemetry.NewEmitter(provider.Meter("test"), lognoop.NewLoggerProvider().Logger("test"), tracenoop.NewTracerProvider().Tracer("test"))
			recorder := telemetrytest.New()
			const reference = "test.device.identity"
			for _, emitter := range []telemetry.Emitter{production, recorder.Emitter()} {
				if err := emitter.WithTenant(device.TenantID).WithDevice(identity).Gauge(ctx, reference, 1,
					telemetry.Attr{Key: string(semconv.SourceKey), Value: "phone"}); err != nil {
					t.Fatal(err)
				}
				resolver, err := phonetarget.New(phonetarget.Config{
					HTTPEmitter: emitter,
					NewClient: func(cfg phoneclient.Config) (phonetarget.API, error) {
						request, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.BaseURL, nil)
						if err != nil {
							return nil, err
						}
						transport := telemetry.InstrumentHTTPTransport(okPhoneTransport{}, cfg.Emitter, "phone")
						_, err = transport.RoundTrip(request)
						return stubPhone{state: phoneclient.StateOK}, err
					},
				}, nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				for _, address := range []string{"192.0.2.10", "192.0.2.11"} {
					device.InternalIP = address
					if _, err := resolver.Resolve(ctx, []lensclient.Device{device}); err != nil {
						t.Fatal(err)
					}
				}
			}

			metrics := recorder.Metrics()
			const duration = semconv.HTTPClientRequestDurationName
			counts := map[string]int{}
			for _, metric := range metrics {
				counts[metric.Name]++
				if !maps.Equal(metric.Attrs, want) {
					t.Errorf("recorder %s attributes = %v, want %v", metric.Name, metric.Attrs, want)
				}
			}
			if !maps.Equal(counts, map[string]int{reference: 1, duration: 2}) {
				t.Errorf("recorder metric counts = %v, want one reference and two HTTP samples", counts)
			}

			var collected metricdata.ResourceMetrics
			if err := reader.Collect(ctx, &collected); err != nil {
				t.Fatal(err)
			}
			counts = map[string]int{}
			for _, scope := range collected.ScopeMetrics {
				for _, metric := range scope.Metrics {
					gauge, ok := metric.Data.(metricdata.Gauge[float64])
					if !ok {
						t.Fatalf("production %s data = %T, want float64 gauge", metric.Name, metric.Data)
					}
					for _, point := range gauge.DataPoints {
						counts[metric.Name]++
						got := map[string]string{}
						for _, attr := range point.Attributes.ToSlice() {
							got[string(attr.Key)] = attr.Value.AsString()
						}
						if !maps.Equal(got, want) {
							t.Errorf("production %s attributes = %v, want %v", metric.Name, got, want)
						}
					}
				}
			}
			if !maps.Equal(counts, map[string]int{reference: 1, duration: 1}) {
				t.Errorf("production series counts = %v, want one reference and one HTTP series after address change", counts)
			}
		})
	}
}

type okPhoneTransport struct{}

func (okPhoneTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
}

func TestCertificateCNMismatchIsUnexpectedBeforeCredential(t *testing.T) {
	const canary = "phone-password-canary"
	var requests atomic.Int32
	server := mismatchedTLSServer(t, func(http.ResponseWriter, *http.Request) {
		requests.Add(1)
	})
	defer server.Close()

	recorder := telemetrytest.New()
	resolver, err := phonetarget.New(phonetarget.Config{
		Targets:  map[string]string{"deskie": server.URL},
		Username: "Polycom",
		Password: phonetarget.NewSecret(canary),
		Timeout:  time.Second,
	}, nil, recorder.Emitter())
	if err != nil {
		t.Fatal(err)
	}
	targets, err := resolver.Resolve(context.Background(), []lensclient.Device{{
		ID:         "deskie",
		InternalIP: "192.0.2.139",
		MACAddress: "48:25:67:90:8b:97",
	}})
	if err != nil {
		if strings.Contains(err.Error(), canary) {
			t.Fatalf("resolve error exposes password: %v", err)
		}
		t.Fatal(err)
	}
	if len(targets) != 1 {
		t.Fatalf("targets = %d, want mismatched phone retained for unreachable state", len(targets))
	}
	state, probeErr := targets[0].API.Probe(context.Background())
	if state != phoneclient.StateUnreachable || probeErr == nil {
		t.Fatalf("Probe() = %q, %v; want unreachable identity failure", state, probeErr)
	}
	if strings.Contains(probeErr.Error(), canary) {
		t.Fatalf("probe error exposes password: %v", probeErr)
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("HTTP requests = %d, want no request or credential after CN mismatch", got)
	}
	if !recorder.HasMetric(semconv.APIUnexpectedName, map[string]string{string(semconv.DeviceIDKey): "deskie"}, 1) {
		t.Fatal("missing api.unexpected metric for certificate identity mismatch")
	}
	for _, metric := range recorder.Metrics() {
		for key, value := range metric.Attrs {
			if strings.Contains(key, canary) || strings.Contains(value, canary) {
				t.Fatalf("metric attribute exposes password: %q=%q", key, value)
			}
		}
	}
}

func TestLensPolicyPasswordUsesGetPolicyByID(t *testing.T) {
	const canary = "policy-password-canary"
	query := &stubLensQuery{responses: []string{
		`{"getDeviceParametersExtended":[{"name":"device.auth.localAdminPassword","policyDeploymentScope":"FAMILY_GROUP","collectionId":"winning-group","collectionName":"voice"}]}`,
		`{"device":{"model":{"hardwareFamily":{"policyFamilyId":"winning-family"}}}}`,
		`{"getPolicies":[{"policyId":"winning-policy","configurationAttributes":[{"name":"device.auth.localAdminPassword"}]}]}`,
		`{"getPolicyById":{"configurationAttributes":[{"name":"device.auth.localAdminPassword","currentValue":"` + canary + `"}]}}`,
	}}
	policy, err := phonetarget.NewLensPolicySource(query)
	if err != nil {
		t.Fatal(err)
	}
	var usedPassword string
	resolver, err := phonetarget.New(phonetarget.Config{
		Password:       phonetarget.NewSecret("configured-password-canary"),
		FromLensPolicy: true,
		NewClient: func(cfg phoneclient.Config) (phonetarget.API, error) {
			usedPassword = cfg.Password
			return stubPhone{state: phoneclient.StateOK}, nil
		},
	}, policy, nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := resolver.Resolve(context.Background(), []lensclient.Device{{
		TenantID: "tenant", ID: "deskie", InternalIP: "192.0.2.139", MACAddress: "48:25:67:90:8b:97",
	}}); err != nil {
		t.Fatal(err)
	}
	if usedPassword != canary {
		t.Fatalf("phone password = %q, want policy password", usedPassword)
	}
	if len(query.documents) != 4 {
		t.Fatalf("Lens query count = %d, want 4", len(query.documents))
	}
	if !strings.Contains(query.documents[0], "getDeviceParametersExtended") ||
		!strings.Contains(query.documents[1], "hardwareFamily") ||
		!strings.Contains(query.documents[2], "getPolicies") ||
		!strings.Contains(query.documents[3], "getPolicyById") ||
		!strings.Contains(query.documents[3], "currentValue") {
		t.Fatalf("unexpected winning-policy query chain: %#v", query.documents)
	}
	winningVariables, ok := query.variables[2].(map[string]any)
	if !ok || winningVariables["groupID"] != "winning-group" ||
		winningVariables["policyFamilyID"] != "winning-family" || winningVariables["scope"] != "FAMILY_GROUP" {
		t.Fatalf("winning-policy variables = %#v", query.variables[2])
	}
	policyVariables, ok := query.variables[3].(map[string]string)
	if !ok || policyVariables["policyID"] != "winning-policy" {
		t.Fatalf("policy variables = %#v, want winning policy ID", query.variables[3])
	}
}

func TestLensPolicyPasswordRejectsAmbiguousSelection(t *testing.T) {
	tests := []struct {
		name      string
		responses []string
		wantError string
	}{
		{
			name: "winning source",
			responses: []string{`{"getDeviceParametersExtended":[
				{"name":"device.auth.localAdminPassword","policyDeploymentScope":"GROUP","collectionId":"one"},
				{"name":"device.auth.localAdminPassword","policyDeploymentScope":"GROUP","collectionId":"two"}
			]}`},
			wantError: "resolve one winning Lens policy source",
		},
		{
			name: "candidate policy",
			responses: []string{
				`{"getDeviceParametersExtended":[{"name":"device.auth.localAdminPassword","policyDeploymentScope":"GROUP","collectionId":"group"}]}`,
				`{"getPolicies":[
					{"policyId":"one","configurationAttributes":[{"name":"device.auth.localAdminPassword"}]},
					{"policyId":"two","configurationAttributes":[{"name":"device.auth.localAdminPassword"}]}
				]}`,
			},
			wantError: "resolve one winning Lens policy",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			policy, err := phonetarget.NewLensPolicySource(&stubLensQuery{responses: tt.responses})
			if err != nil {
				t.Fatal(err)
			}
			_, err = policy.LocalAdminPassword(context.Background(), lensclient.Device{
				TenantID: "tenant", ID: "device", HardwareModel: "model",
			})
			if err == nil || err.Error() != tt.wantError {
				t.Fatalf("LocalAdminPassword() error = %v, want %q", err, tt.wantError)
			}
		})
	}
}

func TestLensPolicySelectionMapsResolvedScopeSelectors(t *testing.T) {
	tests := []struct {
		scope       string
		want        map[string]any
		needsFamily bool
	}{
		{scope: "DEVICE", want: map[string]any{"deviceID": "device"}},
		{scope: "DEVICE_MODEL", want: map[string]any{"deviceModel": "model"}},
		{scope: "SITE", want: map[string]any{"siteID": "collection", "deviceModel": "model"}},
		{scope: "FAMILY_SITE", want: map[string]any{"siteID": "collection", "policyFamilyID": "family"}, needsFamily: true},
		{scope: "GROUP", want: map[string]any{"groupID": "collection", "deviceModel": "model"}},
		{scope: "FAMILY_GROUP", want: map[string]any{"groupID": "collection", "policyFamilyID": "family"}, needsFamily: true},
		{scope: "FAMILY_MODEL", want: map[string]any{"policyFamilyID": "family"}, needsFamily: true},
		{scope: "GLOBAL", want: map[string]any{}},
	}
	for _, tt := range tests {
		t.Run(tt.scope, func(t *testing.T) {
			responses := []string{`{"getDeviceParametersExtended":[{"name":"device.auth.localAdminPassword","policyDeploymentScope":"` + tt.scope + `","collectionId":"collection"}]}`}
			if tt.needsFamily {
				responses = append(responses, `{"device":{"model":{"hardwareFamily":{"policyFamilyId":"family"}}}}`)
			}
			responses = append(responses, `{"getPolicies":[]}`)
			query := &stubLensQuery{responses: responses}
			policy, err := phonetarget.NewLensPolicySource(query)
			if err != nil {
				t.Fatal(err)
			}
			_, err = policy.LocalAdminPassword(context.Background(), lensclient.Device{
				TenantID: "tenant", ID: "device", HardwareModel: "model",
			})
			if err == nil {
				t.Fatal("LocalAdminPassword() unexpectedly succeeded without a policy")
			}
			variables, ok := query.variables[len(query.variables)-1].(map[string]any)
			if !ok || variables["tenantID"] != "tenant" || variables["scope"] != tt.scope {
				t.Fatalf("base variables = %#v", query.variables[len(query.variables)-1])
			}
			for key, want := range tt.want {
				if variables[key] != want {
					t.Fatalf("%s = %#v, want %#v in %#v", key, variables[key], want, variables)
				}
			}
			for _, key := range []string{"deviceID", "deviceModel", "siteID", "groupID", "policyFamilyID"} {
				if _, wanted := tt.want[key]; wanted {
					continue
				}
				if _, present := variables[key]; present {
					t.Fatalf("unexpected selector %s in %#v", key, variables)
				}
			}
		})
	}
}

func TestPolicyFailureFallsBackWithoutLeakingCredential(t *testing.T) {
	const policyCanary = "policy-password-canary"
	const configuredCanary = "configured-password-canary"
	policy := stubPolicy{err: errors.New("upstream reflected " + policyCanary)}
	recorder := telemetrytest.New()
	var usedPassword string
	resolver, err := phonetarget.New(phonetarget.Config{
		Password:       phonetarget.NewSecret(configuredCanary),
		FromLensPolicy: true,
		NewClient: func(cfg phoneclient.Config) (phonetarget.API, error) {
			usedPassword = cfg.Password
			return stubPhone{state: phoneclient.StateOK}, nil
		},
	}, &policy, recorder.Emitter())
	if err != nil {
		t.Fatal(err)
	}

	_, err = resolver.Resolve(context.Background(), []lensclient.Device{{
		ID:         "deskie",
		Name:       policyCanary,
		InternalIP: "192.0.2.139",
		MACAddress: "48:25:67:90:8b:97",
	}})
	if err != nil {
		if strings.Contains(err.Error(), policyCanary) || strings.Contains(err.Error(), configuredCanary) {
			t.Fatalf("resolve error exposes credential: %v", err)
		}
		t.Fatal(err)
	}
	if usedPassword != configuredCanary {
		t.Fatalf("phone used password %q, want configured fallback", usedPassword)
	}
	if policy.calls.Load() != 1 {
		t.Fatalf("policy calls = %d, want 1", policy.calls.Load())
	}
	if !recorder.HasMetric(semconv.APIUnexpectedName, nil, 1) {
		t.Fatal("missing api.unexpected metric for Lens policy fallback")
	}
	for _, metric := range recorder.Metrics() {
		for key, value := range metric.Attrs {
			if strings.Contains(key, policyCanary) || strings.Contains(value, policyCanary) ||
				strings.Contains(key, configuredCanary) || strings.Contains(value, configuredCanary) {
				t.Fatalf("metric attribute exposes credential: %q=%q", key, value)
			}
		}
	}
	if logs := recorder.Logs(); len(logs) != 0 {
		t.Fatalf("policy fallback wrote logs: %#v", logs)
	}
}

func TestLensPolicyFallbackPathsUseConfiguredPassword(t *testing.T) {
	const fallback = "configured-password-canary"
	tests := []struct {
		name      string
		responses []string
		errors    []error
	}{
		{
			name:      "zero winning sources",
			responses: []string{`{"getDeviceParametersExtended":[]}`},
		},
		{
			name: "ambiguous winning sources",
			responses: []string{`{"getDeviceParametersExtended":[
				{"name":"device.auth.localAdminPassword","policyDeploymentScope":"DEVICE"},
				{"name":"device.auth.localAdminPassword","policyDeploymentScope":"GLOBAL"}
			]}`},
		},
		{
			name:      "unsupported scope",
			responses: []string{`{"getDeviceParametersExtended":[{"name":"device.auth.localAdminPassword","policyDeploymentScope":"UNKNOWN"}]}`},
		},
		{
			name: "failed policy read",
			responses: []string{
				`{"getDeviceParametersExtended":[{"name":"device.auth.localAdminPassword","policyDeploymentScope":"DEVICE"}]}`,
				`{"getPolicies":[{"policyId":"winning-policy","configurationAttributes":[{"name":"device.auth.localAdminPassword"}]}]}`,
			},
			errors: []error{nil, nil, errors.New("policy read failed")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			query := &stubLensQuery{responses: tt.responses, errors: tt.errors}
			policy, err := phonetarget.NewLensPolicySource(query)
			if err != nil {
				t.Fatal(err)
			}
			assertConfiguredPasswordFallback(t, policy, fallback)
		})
	}
}

func TestMissingLensPolicySourceUsesConfiguredPassword(t *testing.T) {
	assertConfiguredPasswordFallback(t, nil, "configured-password-canary")
}

func TestResolveFailsFastForInvalidStaticTargetAddress(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		override string
	}{
		{name: "unspecified ip", override: "0.0.0.0"},
		{name: "link-local metadata ip", override: "169.254.169.254"},
		{name: "multicast ip", override: "224.0.0.1"},
		{name: "http scheme", override: "http://192.0.2.10"},
		{name: "empty override", override: "   "},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			policy := &stubPolicy{password: phonetarget.NewSecret("policy-password")}
			var invalidDeviceCalled atomic.Bool
			resolver, err := phonetarget.New(phonetarget.Config{
				Targets:        map[string]string{"deskie": tc.override},
				Password:       phonetarget.NewSecret("configured-password"),
				FromLensPolicy: true,
				Logger:         slog.New(slog.DiscardHandler),
				NewClient: func(cfg phoneclient.Config) (phonetarget.API, error) {
					if cfg.DeviceMAC == "48:25:67:90:8b:97" {
						invalidDeviceCalled.Store(true)
					}
					return stubPhone{state: phoneclient.StateOK}, nil
				},
			}, policy, nil)
			if err != nil {
				t.Fatal(err)
			}

			_, err = resolver.Resolve(context.Background(), []lensclient.Device{
				{
					TenantID:   "tenant",
					ID:         "deskie",
					InternalIP: "192.0.2.139",
					MACAddress: "48:25:67:90:8b:97",
				},
				{
					TenantID:   "tenant",
					ID:         "valid-other",
					InternalIP: "192.0.2.140",
					MACAddress: "48:25:67:90:8b:98",
				},
			})
			if err == nil {
				t.Fatalf("Resolve() succeeded for invalid static override %q; want error", tc.override)
			}
			if invalidDeviceCalled.Load() {
				t.Error("NewClient was called for invalid static override")
			}

			// Single-device static override must also avoid any policy lookup.
			policy.calls.Store(0)
			_, err = resolver.Resolve(context.Background(), []lensclient.Device{{
				TenantID:   "tenant",
				ID:         "deskie",
				InternalIP: "192.0.2.139",
				MACAddress: "48:25:67:90:8b:97",
			}})
			if err == nil {
				t.Fatalf("Resolve() succeeded for single invalid static override %q; want error", tc.override)
			}
			if policy.calls.Load() != 0 {
				t.Errorf("policy calls = %d, want 0 before address validation", policy.calls.Load())
			}
		})
	}
}

func TestResolveSkipsAndLogsInvalidLensAddressWithoutAffectingValidDevices(t *testing.T) {
	t.Parallel()

	const canary = "lens-address-secret-canary"
	cases := []struct {
		name       string
		internalIP string
	}{
		{name: "unspecified ip", internalIP: "0.0.0.0"},
		{name: "http scheme", internalIP: "http://192.0.2.10"},
		{name: "userinfo with secret", internalIP: "https://user:" + canary + "@192.0.2.10"},
		{name: "bare userinfo", internalIP: canary + "@phone.example"},
		{name: "path in address", internalIP: "192.0.2.10/admin"},
		{name: "link-local metadata ip", internalIP: "169.254.169.254"},
		{name: "multicast ip", internalIP: "224.0.0.1"},
		{name: "malformed ip", internalIP: "999.999.999.999"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var logBuf syncLogBuffer
			logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
			recorder := telemetrytest.New()
			policy := &stubPolicy{password: phonetarget.NewSecret("policy-password-" + canary)}
			var contacted sync.Map
			resolver, err := phonetarget.New(phonetarget.Config{
				Password:       phonetarget.NewSecret("configured-password-" + canary),
				FromLensPolicy: true,
				Logger:         logger,
				NewClient: func(cfg phoneclient.Config) (phonetarget.API, error) {
					contacted.Store(cfg.DeviceMAC, cfg.BaseURL)
					return stubPhone{state: phoneclient.StateOK}, nil
				},
			}, policy, recorder.Emitter())
			if err != nil {
				t.Fatal(err)
			}

			targets, err := resolver.Resolve(context.Background(), []lensclient.Device{
				{
					TenantID:   "tenant-a",
					ID:         "valid-before",
					InternalIP: "192.0.2.10",
					MACAddress: "48:25:67:90:8b:91",
				},
				{
					TenantID:   "tenant-a",
					ID:         "bad-lens",
					Name:       canary,
					InternalIP: tc.internalIP,
					MACAddress: "48:25:67:90:8b:92",
				},
				{
					TenantID:   "tenant-a",
					ID:         "valid-after",
					InternalIP: "192.0.2.11",
					MACAddress: "48:25:67:90:8b:93",
				},
			})
			if err != nil {
				t.Fatalf("Resolve() error = %v; want invalid Lens device isolated", err)
			}
			if len(targets) != 2 || targets[0].Device.ID != "valid-before" || targets[1].Device.ID != "valid-after" {
				t.Fatalf("targets = %#v, want [valid-before, valid-after] in inventory order", targets)
			}
			if policy.calls.Load() != 2 {
				t.Errorf("policy calls = %d, want 2 (only valid devices)", policy.calls.Load())
			}
			if _, ok := contacted.Load("48:25:67:90:8b:92"); ok {
				t.Fatal("NewClient was called for invalid Lens device")
			}
			if got, ok := contacted.Load("48:25:67:90:8b:91"); !ok || got != "https://192.0.2.10" {
				t.Fatalf("valid-before contacted = %v (%v), want https://192.0.2.10", got, ok)
			}
			if got, ok := contacted.Load("48:25:67:90:8b:93"); !ok || got != "https://192.0.2.11" {
				t.Fatalf("valid-after contacted = %v (%v), want https://192.0.2.11", got, ok)
			}
			if !recorder.HasMetric(semconv.APIUnexpectedName, map[string]string{string(semconv.DeviceIDKey): "bad-lens"}, 1) {
				t.Fatal("missing api.unexpected metric for invalid Lens device")
			}

			logText := logBuf.String()
			if strings.Contains(logText, canary) {
				t.Fatalf("warning log exposes secret canary: %s", logText)
			}
			var entry struct {
				Level    string `json:"level"`
				Msg      string `json:"msg"`
				DeviceID string `json:"device_id"`
				TenantID string `json:"tenant_id"`
				Error    string `json:"error"`
			}
			if err := json.Unmarshal([]byte(strings.TrimSpace(logText)), &entry); err != nil {
				t.Fatalf("parse structured warning log %q: %v", logText, err)
			}
			if entry.Level != "WARN" || entry.DeviceID != "bad-lens" || entry.TenantID != "tenant-a" || entry.Error == "" {
				t.Fatalf("unexpected structured warning entry: %+v", entry)
			}
		})
	}
}

func TestResolveNormalizesBareIPv6AddressAndSkipsEmptyLensAddress(t *testing.T) {
	t.Parallel()

	var contacted []string
	resolver, err := phonetarget.New(phonetarget.Config{
		Password: phonetarget.NewSecret("configured-password"),
		NewClient: func(cfg phoneclient.Config) (phonetarget.API, error) {
			contacted = append(contacted, cfg.BaseURL)
			return stubPhone{state: phoneclient.StateOK}, nil
		},
	}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	targets, err := resolver.Resolve(context.Background(), []lensclient.Device{
		{ID: "no-ip", MACAddress: "48:25:67:90:8b:97"},
		{ID: "v6-phone", InternalIP: "2001:db8::1", MACAddress: "48:25:67:90:8b:98"},
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if len(targets) != 1 || len(contacted) != 1 || contacted[0] != "https://[2001:db8::1]" {
		t.Fatalf("targets=%#v contacted=%#v, want single https://[2001:db8::1]", targets, contacted)
	}
}

func assertConfiguredPasswordFallback(t *testing.T, policy phonetarget.PolicyPasswordSource, fallback string) {
	t.Helper()
	recorder := telemetrytest.New()
	var usedPassword string
	resolver, err := phonetarget.New(phonetarget.Config{
		Password:       phonetarget.NewSecret(fallback),
		FromLensPolicy: true,
		NewClient: func(cfg phoneclient.Config) (phonetarget.API, error) {
			usedPassword = cfg.Password
			return stubPhone{state: phoneclient.StateOK}, nil
		},
	}, policy, recorder.Emitter())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(context.Background(), []lensclient.Device{{
		TenantID: "tenant", ID: "device", InternalIP: "192.0.2.139", MACAddress: "48:25:67:90:8b:97",
	}}); err != nil {
		t.Fatal(err)
	}
	if usedPassword != fallback {
		t.Fatalf("phone used password %q, want configured fallback", usedPassword)
	}
	if !recorder.HasMetric(semconv.APIUnexpectedName, map[string]string{string(semconv.DeviceIDKey): "device"}, 1) {
		t.Fatal("missing api.unexpected metric for Lens policy fallback")
	}
}

type stubPhone struct {
	state phoneclient.State
	err   error
}

type syncLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type stubPolicy struct {
	password phonetarget.Secret
	err      error
	calls    atomic.Int32
}

type stubLensQuery struct {
	responses []string
	documents []string
	variables []any
	errors    []error
}

func (s *stubLensQuery) Query(_ context.Context, document string, variables, out any) error {
	s.documents = append(s.documents, document)
	s.variables = append(s.variables, variables)
	if len(s.errors) != 0 {
		err := s.errors[0]
		s.errors = s.errors[1:]
		if err != nil {
			return err
		}
	}
	if len(s.responses) == 0 {
		return errors.New("unexpected Lens query")
	}
	response := s.responses[0]
	s.responses = s.responses[1:]
	return json.Unmarshal([]byte(response), out)
}

func mismatchedTLSServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "482567000000"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	server.StartTLS()
	return server
}

func (s *stubPolicy) LocalAdminPassword(context.Context, lensclient.Device) (phonetarget.Secret, error) {
	s.calls.Add(1)
	return s.password, s.err
}

func (s stubPhone) Probe(context.Context) (phoneclient.State, error) {
	return s.state, s.err
}

func (stubPhone) NetworkStats(context.Context) (phoneclient.NetworkStats, error) {
	return phoneclient.NetworkStats{}, nil
}

func (stubPhone) NetworkInfo(context.Context) (phoneclient.NetworkInfo, error) {
	return phoneclient.NetworkInfo{}, nil
}

func (stubPhone) CallLogs(context.Context) (phoneclient.CallLogs, error) {
	return phoneclient.CallLogs{}, nil
}

func (stubPhone) LineInfo(context.Context) ([]phoneclient.Line, error) {
	return nil, nil
}

func (stubPhone) ConfigGet(context.Context, []string) (map[string]phoneclient.ConfigParam, []string, error) {
	return nil, nil, nil
}
