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

func TestValidateLensEndpointSchemesAcceptsDefaultsAndLoopback(t *testing.T) {
	t.Parallel()

	cfg := Default()
	cfg.Phone.Enabled = false
	cfg.OTLP.Endpoint = "https://collector.example:4318"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() rejected default Lens endpoints: %v", err)
	}

	httpLoopbacks := []string{
		"http://localhost/path",
		"http://LOCALHOST:8080/path",
		"http://127.0.0.1/path",
		"http://127.0.0.1:8080/path",
		"http://127.0.0.2:8080/path",
		"http://[::1]/path",
		"http://[::1]:8080/path",
	}
	for _, endpoint := range httpLoopbacks {
		c := cfg
		c.Lens.TokenURL = endpoint
		c.Lens.GraphQLURL = endpoint
		if err := c.Validate(); err != nil {
			t.Fatalf("Validate() rejected loopback HTTP Lens endpoint %q: %v", endpoint, err)
		}
	}

	wsLoopbacks := []string{
		"ws://localhost/stream",
		"ws://LOCALHOST:8080/stream",
		"ws://127.0.0.1/stream",
		"ws://127.0.0.1:8080/stream",
		"ws://127.0.0.2:8080/stream",
		"ws://[::1]/stream",
		"ws://[::1]:8080/stream",
	}
	for _, endpoint := range wsLoopbacks {
		c := cfg
		c.Lens.WebSocketURL = endpoint
		if err := c.Validate(); err != nil {
			t.Fatalf("Validate() rejected loopback WS Lens endpoint %q: %v", endpoint, err)
		}
	}
}

func TestValidateLensEndpointSchemesRejectsInvalidEndpoints(t *testing.T) {
	t.Parallel()

	base := Default()
	base.Phone.Enabled = false
	base.OTLP.Endpoint = "https://collector.example:4318"
	userInfo := "secretuser" + ":" + "secretpass@"

	cases := []struct {
		setting string
		set     func(*Config, string)
		invalid []string
	}{
		{
			setting: "lens.token_url",
			set:     func(c *Config, v string) { c.Lens.TokenURL = v },
			invalid: []string{
				"http://" + userInfo + "remote.example/oauth/token",
				"http://localhost.example/oauth/token",
				"http://0.0.0.0:8080/oauth/token",
				"ftp://" + userInfo + "remote.example/oauth/token",
				"wss://" + userInfo + "remote.example/oauth/token",
				"remote.example/oauth/token",
				"",
				"   ",
				"https:///oauth/token",
				"https://:8443/oauth/token",
				"http://" + userInfo + "/oauth/token",
			},
		},
		{
			setting: "lens.graphql_url",
			set:     func(c *Config, v string) { c.Lens.GraphQLURL = v },
			invalid: []string{
				"http://" + userInfo + "remote.example/graphql",
				"http://localhost.example/graphql",
				"http://0.0.0.0:8080/graphql",
				"ftp://" + userInfo + "remote.example/graphql",
				"wss://" + userInfo + "remote.example/graphql",
				"remote.example/graphql",
				"",
				"   ",
				"https:///graphql",
				"https://:8443/graphql",
				"http://" + userInfo + "/graphql",
			},
		},
		{
			setting: "lens.websocket_url",
			set:     func(c *Config, v string) { c.Lens.WebSocketURL = v },
			invalid: []string{
				"ws://" + userInfo + "remote.example/graphql",
				"ws://localhost.example/graphql",
				"ws://0.0.0.0:8080/graphql",
				"http://127.0.0.1:8080/graphql",
				"https://" + userInfo + "remote.example/graphql",
				"ftp://" + userInfo + "remote.example/graphql",
				"remote.example/graphql",
				"",
				"   ",
				"wss:///graphql",
				"wss://:8443/graphql",
				"ws://" + userInfo + "/graphql",
			},
		},
	}

	for _, tc := range cases {
		for _, raw := range tc.invalid {
			c := base
			tc.set(&c, raw)
			err := c.Validate()
			if err == nil {
				t.Fatalf("Validate() accepted invalid %s %q", tc.setting, raw)
			}
			msg := err.Error()
			if !strings.Contains(msg, tc.setting) {
				t.Fatalf("Validate() error %q for %s did not name the setting", msg, tc.setting)
			}
			for _, forbidden := range []string{"secretuser", "secretpass", "remote.example", "localhost.example", "0.0.0.0"} {
				if strings.Contains(msg, forbidden) {
					t.Fatalf("Validate() error %q echoed URL or credentials (%q)", msg, forbidden)
				}
			}
			if strings.TrimSpace(raw) != "" && strings.Contains(msg, raw) {
				t.Fatalf("Validate() error %q echoed raw URL %q", msg, raw)
			}
		}
	}
}

func TestValidatePyroscopeEndpointAcceptsEmptyHTTPSAndLoopback(t *testing.T) {
	t.Parallel()

	base := Default()
	base.Phone.Enabled = false
	base.OTLP.Endpoint = "https://collector.example:4318"

	valid := []string{
		"",
		"   ",
		"https://pyroscope.example.invalid:4040",
		"https://pyroscope.example.invalid:4040/pyroscope",
		"http://127.0.0.1:4040",
		"http://127.0.0.2:4040",
		"http://localhost:4040",
		"http://LOCALHOST:4040",
		"http://[::1]:4040",
	}
	for _, endpoint := range valid {
		c := base
		c.Profiling.Pyroscope.Endpoint = endpoint
		if err := c.Validate(); err != nil {
			t.Fatalf("Validate() rejected valid profiling.pyroscope.endpoint %q: %v", endpoint, err)
		}
	}
}

func TestValidatePyroscopeEndpointRejectsInvalidEndpoints(t *testing.T) {
	t.Parallel()

	base := Default()
	base.Phone.Enabled = false
	base.OTLP.Endpoint = "https://collector.example:4318"
	userInfo := "secretuser" + ":" + "secretpass@"

	invalid := []string{
		"http://pyroscope.example.invalid:4040",
		"http://" + userInfo + "pyroscope.example.invalid:4040",
		"http://localhost.example:4040",
		"http://0.0.0.0:4040",
		"ftp://pyroscope.example.invalid:4040",
		"file:///tmp/pyroscope",
		"wss://pyroscope.example.invalid:4040",
		"pyroscope.example.invalid:4040",
		"https:///pyroscope",
		"https://:4040",
		"://bad",
		"https://" + userInfo + "pyroscope.example.invalid:4040",
		"https://secretuser@localhost:4040",
		"http://" + userInfo + "localhost:4040",
		"https://pyroscope.example.invalid:4040?tenant=example",
		"https://pyroscope.example.invalid:4040?",
		"http://localhost:4040?tenant=example",
		"https://pyroscope.example.invalid:4040#section-canary",
		"https://pyroscope.example.invalid:4040#",
		"http://localhost:4040#section-canary",
		" https://pyroscope.example.invalid:4040",
		"https://pyroscope.example.invalid:4040 ",
	}

	for _, raw := range invalid {
		c := base
		c.Profiling.Pyroscope.Endpoint = raw
		err := c.Validate()
		if err == nil {
			t.Fatalf("Validate() accepted invalid profiling.pyroscope.endpoint %q", raw)
		}
		msg := err.Error()
		if !strings.Contains(msg, "profiling.pyroscope.endpoint") {
			t.Fatalf("Validate() error %q for %q did not name profiling.pyroscope.endpoint", msg, raw)
		}
		for _, forbidden := range []string{"secretuser", "secretpass", "pyroscope.example.invalid", "localhost.example", "0.0.0.0", "tenant=example", "section-canary"} {
			if strings.Contains(msg, forbidden) {
				t.Fatalf("Validate() error %q echoed URL or credentials (%q)", msg, forbidden)
			}
		}
		if strings.TrimSpace(raw) != "" && strings.Contains(msg, raw) {
			t.Fatalf("Validate() error %q echoed raw URL %q", msg, raw)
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
