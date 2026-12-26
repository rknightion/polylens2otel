---
kind: guide
reader: operator
---

# Configuration

Precedence is defaults, YAML, then environment. Environment names start with `PL2O_`; double underscores represent nesting. For example, `otlp.endpoint` becomes `PL2O_OTLP__ENDPOINT`.

Credentials are environment-only. The loader rejects a YAML file containing any of these values:

- Lens client secret
- Phone administrator password
- Grafana Cloud token (optional; needed only with Grafana Cloud, and then set together with `otlp.grafana_cloud.instance_id`)
- Pyroscope basic-auth password

The generated [environment reference](env-vars.md) describes the `PL2O_` keys.

## OTLP authentication and TLS

For backends other than Grafana Cloud, leave `otlp.grafana_cloud` unset and pass these OpenTelemetry SDK variables to the exporter process. Keep header values out of YAML and use a TLS endpoint when they carry credentials.

| Setting | Purpose |
| --- | --- |
| `OTEL_EXPORTER_OTLP_HEADERS` | Comma-separated `key=value` request headers for HTTP and gRPC. Percent-encode spaces and other special characters in values. |
| `OTEL_EXPORTER_OTLP_CERTIFICATE` | Path to a PEM file containing the CA certificates used to verify the receiver. |
| `OTEL_EXPORTER_OTLP_CLIENT_CERTIFICATE` | Path to the PEM client certificate for mutual TLS. Set it together with the client key. |
| `OTEL_EXPORTER_OTLP_CLIENT_KEY` | Path to the PEM private key for the client certificate. |

The SDK also accepts signal-specific forms, with `METRICS_`, `LOGS_` or `TRACES_` after `OTEL_EXPORTER_OTLP_`. For example, use `OTEL_EXPORTER_OTLP_LOGS_HEADERS` for logs only. HTTP exporters with either general or signal-specific headers do not follow redirects. Grafana Cloud credentials take precedence over environment headers; the Grafana Cloud HTTP path still refuses redirects and uses the system trust store rather than these certificate variables.

- **Compose:** The [reference Compose file](https://github.com/rknightion/polylens2otel/blob/main/deploy/docker-compose.yaml) forwards these variables from the environment or `deploy/.env`. Set certificate paths as seen inside the container and use a Compose override to mount those files read-only.
- **Helm:** Put header variables in the Secret named by `existingSecret`. Put certificate paths in `extraEnv`, and mount the files read-only with `extraVolumes` and `extraVolumeMounts`.

## Multiple tenants

Set `lens.tenants` to a list of tenant IDs. Leave it empty to query the tenant list and discover them. Every emitted metric, log and span receives `tenant.id` at the telemetry boundary.

At startup, the exporter trims whitespace from configured or discovered IDs, ignores blank entries and keeps the first occurrence of each ID. Before upgrading, replace a configured list containing only blank entries with valid IDs or an empty list. Otherwise, the exporter rejects the configuration at startup.

Lens collection is enabled when both `lens.client_id` and `lens.client_secret` are set. They must be configured together. When both are absent, Lens polling, CDR collection and streaming are disabled; the exporter continues with self-observability and any explicit static phone targets.

Before upgrading, set all Lens collector intervals to positive durations when Lens collection is enabled. The exporter rejects a zero or negative interval at startup; see the [environment reference](env-vars.md) for the affected settings.

## Phone targets

Lens supplies each device's `internalIp`, but that value can be stale or wrong. `phone.targets` is a map from Lens device ID to a fixed host and takes precedence:

```yaml
phone:
  targets:
    '<device-id>': phone-a.example.net
```

The exporter does not scan. It contacts only the Lens-provided address or the operator's override. Before any password is sent, the phone certificate CN must match the Lens MAC address.

For phone-only operation without Lens credentials, each target key must instead be the certificate's 12-hex-digit MAC. Only static targets are contacted, `phone.auth.password` supplies the fallback credential, and the default policy lookup records `polylens2otel.api.unexpected` before using that fallback. Configure zero or one distinct `lens.tenants` ID after normalisation; an empty list stamps the reserved `_discovery` tenant.

If you enable phone collection, replace any zero or negative status, lines or configuration polling interval before upgrading. Omit the setting to keep its default, or set a positive duration as listed in the [environment reference](env-vars.md). Otherwise, the exporter refuses to start.

## Phone configuration parameters

`phone.config_params` is the read-only allowlist requested by the phone configuration collector. It accepts at most 50 parameters, which bounds both the phone configuration response and the resulting metric-series count. Keep the list focused on values that are useful to observe.

## Policy passwords

`phone.auth.from_lens_policy` defaults to `true`. The exporter reads `device.auth.localAdminPassword` from the already-selected winning Lens policy and falls back to the configured password on failure. The value is held in a redacting type and never becomes a log or telemetry attribute.

To restore environment-configured password-only authentication, set `phone.auth.from_lens_policy: false` in YAML or `PL2O_PHONE__AUTH__FROM_LENS_POLICY=false` in the environment. In that mode the exporter does not query Lens for a policy password.
