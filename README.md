# polylens2otel - OpenTelemetry exporter for Poly Lens and Poly Edge phones

[![Documentation](https://img.shields.io/badge/docs-m7kni.io-003f40)](https://m7kni.io/polylens2otel/)
[![Release](https://img.shields.io/github/v/release/rknightion/polylens2otel)](https://github.com/rknightion/polylens2otel/releases)
[![CI](https://github.com/rknightion/polylens2otel/actions/workflows/ci.yml/badge.svg)](https://github.com/rknightion/polylens2otel/actions/workflows/ci.yml)
[![OpenSSF Scorecard](https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fapi.scorecard.dev%2Fprojects%2Fgithub.com%2Frknightion%2Fpolylens2otel%2F&query=%24.score&label=OpenSSF%20Scorecard&suffix=%2F10)](https://api.scorecard.dev/projects/github.com/rknightion/polylens2otel/)
[![Licence: Apache-2.0](https://img.shields.io/badge/licence-Apache--2.0-003f40)](LICENSE)

`polylens2otel` reads Poly Lens cloud (GraphQL and `deviceStream` WebSocket) and Poly Edge desk-phone REST state and exports OpenTelemetry metrics and call detail record (CDR) logs, plus traces of exporter activity, to an OTLP endpoint such as Grafana Cloud or an OpenTelemetry Collector. It runs as a single Go process with no Prometheus scrape endpoint; its only listener is the loopback `/healthz` endpoint (default `127.0.0.1:9464`) for local `-healthcheck` probes.

The exporter is read-only by construction. Lens GraphQL mutations are rejected before network I/O, and phone access is limited to documented GET endpoints plus the POST-only `config/get` reader after verifying each phone's TLS certificate CN against its Lens MAC address.

```mermaid
flowchart LR
    Lens["Poly Lens Cloud (GraphQL + deviceStream WS)"] --> Exporter["polylens2otel (read-only Go binary)"]
    Phones["Poly Edge phones (local REST, MAC CN verified)"] --> Exporter
    Exporter --> State["Checkpoint store (/var/lib/polylens2otel)"]
    Exporter --> OTLP["OTLP endpoint (Grafana Cloud or OTel Collector)"]
    OTLP --> Backends["Metrics, CDR logs and traces"]
```

## Quick start

Prebuilt binaries are published on [GitHub Releases](https://github.com/rknightion/polylens2otel/releases), signed multi-arch distroless container images on [GHCR](https://github.com/rknightion/polylens2otel/pkgs/container/polylens2otel) (`ghcr.io/rknightion/polylens2otel`), and the Helm chart as an [OCI package](https://github.com/rknightion/polylens2otel/pkgs/container/charts%2Fpolylens2otel).

For a local run, unpack the release binary into `bin/` or run `just build` from a
source checkout. Save [config.example.yaml](config.example.yaml) as `config.yaml` in
the directory containing `bin/`. Set an OTLP endpoint and a writable state directory.
Supply credentials through `PL2O_` environment variables as shown in
[Getting started](docs/getting-started.md#build-from-source).

Check the configuration offline, then start the exporter if the check passes.

```sh
bin/polylens2otel -config config.yaml -check-config
bin/polylens2otel -config config.yaml
```

See [Compose setup](docs/getting-started.md#container) for the container's configuration
mount and environment file. For Kubernetes, follow the [Helm setup](docs/getting-started.md#helm)
to supply credentials through `existingSecret`. Both run as UID/GID 65532 and persist
checkpoints under `/var/lib/polylens2otel` by default.

## What it reports

| Source | Signals | Coverage | Reference |
| --- | --- | --- | --- |
| Poly Lens Cloud | Metrics, logs | Device connectivity, detection and config-request age, firmware compliance, active calls, `deviceStream` state and CDR rows as OTLP logs | [Signals](docs/signals.md) |
| Poly Edge phones | Metrics, logs | API health enum, uptime, RX/TX packet counters, logical line registration, network info, allowlisted config sources and local call records | [Signals](docs/signals.md) |
| Exporter | Metrics, logs, traces | Collector, HTTP client, auth, stream, checkpoint and build health, plus optional Pyroscope continuous profiling | [Telemetry](docs/telemetry.md) |

Call-quality data is not available from the supported APIs. There are no MOS, jitter, packet-loss, latency or codec metrics here - handset SIP voice quality belongs in a separate exporter such as [rfc6035-2otel](https://github.com/rknightion/rfc6035-2otel). The exporter also does not scan networks or open a syslog receiver; see [Comparison and omissions](docs/comparison.md) and [Security](docs/security.md).

## Included artefacts

- **Documentation:** [m7kni.io/polylens2otel](https://m7kni.io/polylens2otel/) (`docs/`)
- **Container and Compose:** `Dockerfile`, [GHCR image](https://github.com/rknightion/polylens2otel/pkgs/container/polylens2otel) and [deploy/docker-compose.yaml](deploy/docker-compose.yaml)
- **Helm chart:** [charts/polylens2otel](charts/polylens2otel) and [GHCR OCI chart](https://github.com/rknightion/polylens2otel/pkgs/container/charts%2Fpolylens2otel)
- **Grafana assets:** generated dashboard at [dashboards/polylens2otel.json](dashboards/polylens2otel.json) and alert rules at [alerts/polylens2otel.yaml](alerts/polylens2otel.yaml)

## Build and check

```sh
just build
just check
just image
```

Install [uv](https://docs.astral.sh/uv/getting-started/installation/) before running the checks. The Python version and locked tools are for the repository helpers only; the exporter builds and runs without Python.

`just build` embeds the resolved version, source commit and UTC build date in the binary. `just image` passes the same three values into the image build; without explicit overrides they are derived from the local Git checkout and the current UTC time. Published release images carry the release version, the release commit and their UTC build date. The mutable `:main` image is an edge build rather than a release image; use a release tag when deployment needs a fixed version.

## Reporting problems

Report a bug or ask for a change in [GitHub issues](https://github.com/rknightion/polylens2otel/issues). Security reports go through [SECURITY.md](SECURITY.md).

## Licence

Apache-2.0. See [LICENSE](LICENSE).
