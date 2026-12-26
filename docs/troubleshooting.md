---
kind: guide
reader: operator
---

# Troubleshooting

## Collector run failed

A failed collector run writes `collector run failed` to standard error at warning level, with `collector` and `error` fields, unless the warning is suppressed. Check the error for the affected collector's cause. The warning follows `log.level` and `log.format`; for example, `log.level: error` suppresses it. The scheduler still records the failure in its [self-observability metrics](signals.md#self-observability).

## `api_disabled`

TLS succeeded and the certificate matched, but an unauthenticated management request returned 404. Check `apps.restapi.enabled` in the phone configuration. This is not a routing failure.

## `auth_failed`

The phone was reached and identified, but the probe received a 401 without a challenge or the Digest request returned 401. Check the configured username and password, including any [policy-derived password](configuration.md#policy-passwords).

## `unreachable`

TCP/TLS failed, or the certificate CN did not match the Lens MAC. Check the static per-device override before trusting Lens `internalIp`; Lens inventory addresses can be stale.

## A line exists but is unregistered

A single line whose SIP address and label look like the phone model is the factory placeholder. The provisioning policy has not delivered the real registration. `polyphone.config_param_source{param="reg.1.address",source="default"}` distinguishes this case.

## CDR logs don't appear

Use `{service_name="polylens2otel"} | event_name="polylens.cdr"`. CDR metadata is not a Loki stream label. Empty CDR windows are normal, and late records can take a few minutes to become queryable.

## Lens pagination errors

An error reporting a repeated `nextToken` or `endCursor` means Lens returned a continuation cursor already seen in that request. Check the Lens API response and contact Poly support if the response continues to repeat the cursor. Device inventory collection discards the incomplete result; if this happens during startup, the exporter exits. A CDR run leaves its saved watermark unchanged, so records emitted before the error can appear again on the next run.

## No WebSocket messages

`deviceStream` is edge-triggered. It sends no snapshot and no keepalive data. A quiet stream is normal; polling remains the source of truth.

## Container is unhealthy

The health listener is loopback-only (`health.listen`, default `127.0.0.1:9464`). Run `polylens2otel -healthcheck` inside the container (passing `-config <path>` if `health.listen` is customized in YAML rather than `PL2O_HEALTH__LISTEN`), or confirm that the configuration file is readable and the state directory is writable by UID 65532 and required OTLP and environment credentials are present.
