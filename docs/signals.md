---
kind: reference
reader: user
---

# Signals

See the generated [telemetry reference](telemetry.md) for the complete OTLP metric, span, log-event and attribute contract generated from `telemetry/registry`.

## Lens metrics

| OTLP name | Prometheus name | Meaning |
|---|---|---|
| `polylens.device.connected` | `polylens_device_connected` | Lens connection state |
| `polylens.device.last_detected_seconds` | `polylens_device_last_detected_seconds` | Age of the last detection |
| `polylens.device.last_config_request_seconds` | `polylens_device_last_config_request_seconds` | Age of the last configuration request |
| `polylens.device.firmware_info` | `polylens_device_firmware_info` | Current version and build |
| `polylens.device.firmware_current` | `polylens_device_firmware_current` | Installed version matches the latest available version |
| `polylens.device.active_calls` | `polylens_device_active_calls` | Active calls grouped by state |
| `polylens.stream.connected` | `polylens_stream_connected` | WebSocket connection state |

Each firmware poll makes one latest-version lookup per product ID and reuses the result for devices with that product ID. A lookup can retry. If it fails, the poll stops, so later devices do not receive an updated `polylens.device.firmware_current` value in that run.

After a successful active-call poll, a previously observed state is set to zero when it has no calls, when the device disappears, or when its series attributes change. States never observed by the running exporter have no initial zero.

## Phone metrics

| OTLP name | Prometheus name | Meaning |
|---|---|---|
| `polyphone.uptime_seconds` | `polyphone_uptime_seconds` | Phone uptime |
| `polyphone.network.packets` | `polyphone_network_packets_total` | Monotonic RX/TX packet counts |
| `polyphone.line.registered` | `polyphone_line_registered` | Registration state per logical line |
| `polyphone.lines_total` | `polyphone_lines_total` | Logical line count after duplicate line-key records are collapsed |
| `polyphone.config_param_source` | `polyphone_config_param_source` | Source of an allowlisted configuration parameter |
| `polyphone.api_state` | `polyphone_api_state` | Full current-state enum: `state` is one of `ok`, `api_disabled`, `auth_failed` or `unreachable`; the current state is `1` and every noncurrent state is `0` |
| `polyphone.network.info` | `polyphone_network_info` | Current network configuration; dimensions are DHCP state, DHCP server, gateway, subnet mask, and boot-server option (never the phone address) |
| `polyphone.calls` | `polyphone_calls_total` | New call-log records by `direction` (`placed`, `received`, or `missed`) |

The packet counter adds the change in each phone's RX and TX totals on each poll. If a phone's total decreases, the counter adds the current total as packets observed since the reset. The first poll after an exporter restart adds the phone's current total.

## Metric series identity

The shared device portion of metric-series identity uses these attributes:
`tenant.id`, `device.id`, `device.name`, `device.mac`, `device.model`, and
`site.name` when available. Each metric can additionally have its documented
dimensions, such as `state` for `polyphone.api_state`. `net.host.ip` is
deliberately excluded: a device address can change, and it must not create a
new metric series. Consumers should treat this as the public metric identity
contract and must not group, alert, or join device metric series by IP address.

Streamed device updates use the polled inventory's hardware model and available site name. Metadata changes are picked up without restarting the WebSocket; a changed attribute creates a different metric series. If a stream update has no site ID, it has no `site.name`. If no inventory entry matches the device, the stream uses its product ID as `device.model`.

If your queries filter streamed `device.model` by product ID, update them to use the inventory hardware model. Otherwise, they can miss streamed updates.

## Self-observability

Self-observability uses the `polylens2otel.*` namespace, except for the names every exporter shares, which
come from the [shared registry](https://github.com/rknightion/.github/tree/main/telemetry/registry) under
`io.m7kni.exporter.*`. The generated dashboard accounts for every metric in `spec/signal-catalog.json`.

| OTLP metric | Prometheus name | What it means |
| --- | --- | --- |
| `io.m7kni.exporter.collector.last_success.timestamp` | `io_m7kni_exporter_collector_last_success_timestamp_seconds` | Unix time of the last successful run; absent until the first success |
| `io.m7kni.exporter.collector.duration` | `io_m7kni_exporter_collector_duration_seconds` (histogram) | Time each run took, with `error.type` when it failed |
| `io.m7kni.exporter.collector.errors` | `io_m7kni_exporter_collector_errors_total` | Failed runs and non-fatal phone probe errors, with `error.type` |

All three, the other scheduler and ingest metrics and the collector spans name the collector with
`io.m7kni.exporter.collector.name`. `error.type` is one of `timeout`, `canceled`, `panic` or `_OTHER`.
Each phone collector counts a probe error for the affected tenant and skips that phone. The status
collector reports it as `unreachable` in `polyphone.api_state`. A probe error alone does not fail
the run or change its availability. The `api_disabled` and `auth_failed` states are not probe
errors. Probe errors have no device attribute; use `polyphone.api_state` to identify the phone.

Each `lens.cdr` run and its scheduler metrics and span belong to the tenant being collected. Other
collector runs are shared, and their scheduler metrics and spans are recorded once per tenant.
Summing those other runs across tenants counts the same run more than once. Phone probe error counts
are attributed only to the affected tenant, even though the phone collector run covers all tenants.

## Upgrading from the old collector names

The old names are gone, with no period with both. Update your own dashboards, alerts and recording rules.
Otherwise, queries using the old names stop receiving data and alerts may stop firing. The duration
histogram records every run; use its sum and count to calculate a mean instead of reading the last-run gauge.

| Old OTLP name | New OTLP name | Old Prometheus name | New Prometheus name |
| --- | --- | --- | --- |
| `polylens2otel.collector.duration` (gauge) | `io.m7kni.exporter.collector.duration` (histogram) | `polylens2otel_collector_duration` | `io_m7kni_exporter_collector_duration_seconds_bucket`, `_sum`, `_count` |
| attribute `collector.id` | attribute `io.m7kni.exporter.collector.name` | label `collector_id` | label `io_m7kni_exporter_collector_name` |

Existing call-record checkpoints are retained across an upgrade; see [Call-record logs](#call-record-logs).

## Grafana dashboard

`just gen` generates a Grafana dashboard API v2 resource at
`dashboards/polylens2otel.json` and its dedicated folder at
`dashboards/_folder.json`. The single dynamic dashboard uses tabs for Overview,
Lens fleet, Phone REST, Calls and logs, Self-o11y, Traces, and Profiles. Tenant,
site, device, and collector variables scope the fleet; the Overview also repeats
a compact health row for each selected device.

Collector duration panels show the mean since the exporter started. The time since last successful
collection has no line until the collector first succeeds after startup.
The stream message panel shows a gauge reset to zero on each device update; it does not measure the time since the last message.

The firmware inventory shows the latest installed version and build per tenant and device. Its status is `Unknown` when no firmware check sample is available, `Outdated` or `Current` otherwise. The phone API state table shows the latest active probe state per tenant and device. The running build table shows the last reported sample time for each tenant. Shared collector panels select `service_name="polylens2otel"` to exclude other exporters.

The generated [alert rules](https://github.com/rknightion/polylens2otel/blob/main/alerts/polylens2otel.yaml) cover a disabled phone API, an unregistered line, a failed collector run and missing exporter build samples. Empty results are treated as OK; query errors enter the Error state. The silence rule checks for build samples across the whole data source, so one reporting exporter can mask another that has stopped reporting.

Every catalog metric, log event, trace family, and configured Pyroscope profile
type must appear in at least one panel. `just gen-check` enforces that
coverage and validates backend-normalized Prometheus names so a plausible but
nonexistent `_seconds` or `_ratio` suffix cannot silently pass the dashboard
gate.

On `main`, `.github/workflows/grafana-sync.yml` publishes both resources to the
`polylens2otel/` directory of `m7kni/gc-gitsync-m7kni`. That repository is
the Grafana GitSync source of truth; do not push this dashboard directly through
the Grafana API because an out-of-band save would diverge from GitSync.

At process start the exporter emits the `polylens2otel.startup` event with the
`version`, `commit`, and `build.date` attributes. `polylens2otel.build_info` is
a metric with the same build metadata.

## Call-record logs

Each new Lens CDR row is an OTLP log with `event.name=polylens.cdr`. Each new phone call-log row is an OTLP log with `event.name=polyphone.call_record`. Call-record attributes are Loki structured metadata. Only `service_name` is a stream label, so query the stream first and filter the event afterward:

```logql
{service_name="polylens2otel"} | event_name="polylens.cdr"
```

For phone call records, use:

```logql
{service_name="polylens2otel"} | event_name="polyphone.call_record"
```

`event_name` and every call-record field, including direction, remote party, line, duration, disposition, and start time, are structured metadata rather than Loki stream labels.

Phone call-log timestamps are local wall-clock values without an offset. The
collector reads each phone's `tcpIpApp.sntp.olsonTimezoneID` setting and applies
that IANA timezone, including its daylight-saving rules, before emitting the
event timestamp. A missing, unsupported, or invalid timezone fails the
collector rather than emitting a guessed timestamp.

Both Lens CDR and phone call-log checkpoints keep a monotonic floor and emitted deduplication keys. The floor is normally 72 hours behind the latest emitted start time, not the current time. Each checkpoint retains at most 4096 keys; reaching the cap can advance the floor further. Unseen records at or after the saved floor are eligible regardless of poll order or direction; records before it are ignored, even if they arrive late. A successful checkpoint prevents retained records from being replayed.

An existing checkpoint without a floor starts with its floor at the saved latest start time. Earlier records are ignored after upgrading, even when they are less than 72 hours old. Keep the state directory across the upgrade to avoid replaying previously collected records.

Rows without parseable event timestamps are dropped. Duration is computed from `startTime` and `endTime`; deduplication uses `deviceId + startTime` because Lens returns a null CDR ID.
