package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadPrecedenceAndDoubleUnderscoreEnv(t *testing.T) {
	t.Setenv("PL2O_OTLP__ENDPOINT", "https://env.example/otlp")
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("otlp:\n  endpoint: https://file.example/otlp\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.OTLP.Endpoint; got != "https://env.example/otlp" {
		t.Fatalf("endpoint = %q", got)
	}
	if got := cfg.Collectors.LensDevices; got != time.Minute {
		t.Fatalf("lens devices interval = %s", got)
	}
}

func TestDefaultIncludesWave3PhoneCollectorIntervals(t *testing.T) {
	t.Parallel()

	cfg := Default()
	if got := cfg.Collectors.PhoneCallLogs; got != 5*time.Minute {
		t.Fatalf("phone call logs interval = %s; want 5m", got)
	}
	if got := cfg.Collectors.PhoneNetworkInfo; got != 5*time.Minute {
		t.Fatalf("phone network info interval = %s; want 5m", got)
	}
}

func TestDefaultUsesLensPolicyForPhoneAuthentication(t *testing.T) {
	t.Parallel()

	if !Default().Phone.Auth.FromLensPolicy {
		t.Fatal("phone.auth.from_lens_policy = false; want true")
	}
}

func TestLoadRejectsSecretsInYAML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	secretYAML := "lens:\n  client_" + "secret: \"canary\"\n"
	if err := os.WriteFile(path, []byte(secretYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("Load accepted a YAML secret")
	}
}

func TestValidateAllowsPlainOTLPEndpointWithoutCredentials(t *testing.T) {
	for _, endpoint := range []string{"http://collector.example:4318", "https://collector.example:4318"} {
		cfg := Default()
		cfg.Phone.Enabled = false
		cfg.OTLP.Endpoint = endpoint
		if err := cfg.Validate(); err != nil {
			t.Fatalf("%s: %v", endpoint, err)
		}
	}
}

func TestValidateRejectsHalfConfiguredGrafanaCloudCredentials(t *testing.T) {
	cfg := Default()
	cfg.OTLP.Endpoint = "https://example.com/otlp"
	cfg.OTLP.GrafanaCloud.InstanceID = "1"
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "otlp.grafana_cloud.token") {
		t.Fatalf("instance without token: %v", err)
	}
	cfg.OTLP.GrafanaCloud.InstanceID = ""
	cfg.OTLP.GrafanaCloud.Token = "secret"
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "otlp.grafana_cloud.instance_id") {
		t.Fatalf("token without instance: %v", err)
	}
}

func TestValidateRequiresPhoneOverrideSafetyFields(t *testing.T) {
	cfg := Default()
	cfg.Lens.ClientID = "id"
	cfg.Lens.ClientSecret = "secret"
	cfg.OTLP.Endpoint = "https://example.com/otlp"
	cfg.OTLP.GrafanaCloud.InstanceID = "1"
	cfg.OTLP.GrafanaCloud.Token = "token"
	cfg.Phone.Auth.Password = "password"
	cfg.Phone.Targets = map[string]string{"device": "phone.example"}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidateAllowsStaticPhoneDeploymentWithoutLensCredentials(t *testing.T) {
	cfg := Default()
	cfg.OTLP.Endpoint = "https://example.com/otlp"
	cfg.OTLP.GrafanaCloud.InstanceID = "1"
	cfg.OTLP.GrafanaCloud.Token = "token"
	cfg.Phone.Auth.Password = "password"
	cfg.Phone.Targets = map[string]string{"482567000001": "phone.example"}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v; want static phone-only deployment accepted", err)
	}
}

func TestValidateRejectsUnverifiableStaticPhoneIdentityWithoutLensCredentials(t *testing.T) {
	cfg := Default()
	cfg.OTLP.Endpoint = "https://example.com/otlp"
	cfg.OTLP.GrafanaCloud.InstanceID = "1"
	cfg.OTLP.GrafanaCloud.Token = "token"
	cfg.Phone.Auth.Password = "password"
	cfg.Phone.Targets = map[string]string{"device-alias": "phone.example"}

	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "12-hex-digit MAC") {
		t.Fatalf("Validate() error = %v; want static target identity error", err)
	}
}

func TestDefaultHealthListenIsLoopback(t *testing.T) {
	t.Parallel()

	if got := Default().Health.Listen; got != "127.0.0.1:9464" {
		t.Fatalf("Default().Health.Listen = %q, want 127.0.0.1:9464", got)
	}
}

func TestValidateHealthListenRequiresLoopback(t *testing.T) {
	t.Parallel()

	for _, valid := range []string{"127.0.0.1:9464", "localhost:9464", "[::1]:9464", "127.0.0.1:0"} {
		cfg := Default()
		cfg.Phone.Enabled = false
		cfg.OTLP.Endpoint = "http://collector.example:4318"
		cfg.Health.Listen = valid
		if err := cfg.Validate(); err != nil {
			t.Fatalf("Validate() rejected loopback health.listen %q: %v", valid, err)
		}
	}

	for _, invalid := range []string{"", "0.0.0.0:9464", ":9464", "[::]:9464", "example.com:9464", "127.0.0.1:", "127.0.0.1"} {
		cfg := Default()
		cfg.Phone.Enabled = false
		cfg.OTLP.Endpoint = "http://collector.example:4318"
		cfg.Health.Listen = invalid
		if err := cfg.Validate(); err == nil {
			t.Fatalf("Validate() accepted non-loopback/invalid health.listen %q", invalid)
		}
	}
}

func TestValidatePhoneTargetsAddressValidation(t *testing.T) {
	t.Parallel()

	newCfg := func(target string) Config {
		cfg := Default()
		cfg.OTLP.Endpoint = "https://example.com/otlp"
		cfg.Phone.Auth.Password = "password"
		cfg.Phone.Targets = map[string]string{"482567000001": target}
		return cfg
	}

	for _, valid := range []string{
		"192.0.2.10",
		"192.0.2.10:8443",
		"2001:db8::1",
		"[2001:db8::1]",
		"[2001:db8::1]:8443",
		"phone.example",
		"phone.example:8443",
		"https://192.0.2.10",
		"https://127.0.0.1:8443",
		"https://phone.example/",
		"HTTPS://phone.example",
	} {
		cfg := newCfg(valid)
		if err := cfg.Validate(); err != nil {
			t.Errorf("Validate() rejected valid phone target %q: %v", valid, err)
		}
	}

	for _, invalid := range []string{
		"",
		"   ",
		"http://192.0.2.10",
		"ftp://192.0.2.10",
		"file:///etc/passwd",
		"user@192.0.2.10",
		"192.0.2.10@phone.example",
		"https://user@192.0.2.10",
		"192.0.2.10/api",
		"https://192.0.2.10/api",
		"192.0.2.10?a=1",
		"192.0.2.10#frag",
		"999.999.999.999",
		"bad host.example",
		"-bad.example",
		"bad..example",
		"bad_host.example",
		":443",
		"192.0.2.10:",
		"192.0.2.10:0",
		"192.0.2.10:70000",
		"192.0.2.10:abc",
		"0.0.0.0",
		"::",
		"169.254.169.254",
		"::ffff:169.254.169.254",
		"224.0.0.1",
		"255.255.255.255",
		"fe80::1",
		"fe80::1%eth0",
		"192.0.2.10\r\n",
	} {
		cfg := newCfg(invalid)
		if err := cfg.Validate(); err == nil {
			t.Errorf("Validate() accepted invalid phone target %q", invalid)
		}
	}
}
