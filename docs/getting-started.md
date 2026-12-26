---
kind: guide
reader: operator
---

# Getting started

## Requirements

- Go 1.27.5 or a container runtime
- Poly Lens OAuth client credentials
- A Poly Edge phone account with read access to the management API
- An OTLP endpoint that accepts metrics, logs and traces

## Build from source

```sh
just build
cp config.example.yaml config.yaml
```

Edit only non-secret settings in `config.yaml`. Supply credentials in the process environment:

```sh
export PL2O_LENS__CLIENT_ID='<client-id>'
export PL2O_LENS__CLIENT_SECRET='<client-secret>'
export PL2O_PHONE__AUTH__PASSWORD='<phone-password>'
export PL2O_OTLP__ENDPOINT='https://otlp.example.com/otlp'
# Grafana Cloud only. Omit both for another OTLP collector.
export PL2O_OTLP__GRAFANA_CLOUD__INSTANCE_ID='<instance-id>'
export PL2O_OTLP__GRAFANA_CLOUD__TOKEN='<token>'
```

Check the file and environment settings before starting the exporter:

```sh
bin/polylens2otel -config config.yaml -check-config
```

The check includes the log settings. It exits 0 when its checks pass or 1 with a diagnostic on standard error when they fail. Missing required settings name the corresponding environment variables. It does not start the runtime, write state or use the network, so it cannot check credentials, connectivity, client-specific settings or whether the state directory is writable. Do not combine `-check-config` with `-version` or `-healthcheck`; doing so exits 2.

Start the exporter with the same file and environment:

```sh
bin/polylens2otel -config config.yaml
```

For other receivers, see [OTLP authentication and TLS](configuration.md#otlp-authentication-and-tls).

Keep the state directory writable by the process. Startup fails if it cannot persist checkpoints. The loopback `/healthz` endpoint defaults to `127.0.0.1:9464`; the container `HEALTHCHECK` and `-healthcheck` flag probe it locally. Because the image's default `HEALTHCHECK` runs `-healthcheck` without `-config`, changing `health.listen` in a mounted YAML file requires setting `PL2O_HEALTH__LISTEN` or overriding the container `healthcheck` to pass `-config <path>` (as `deploy/docker-compose.yaml` does).

## Container

The Compose reference expects a sibling `.env` file and a host configuration at `/opt/polylens2otel/config.yaml`. Keep `.env` mode `0600`; don't put credentials in the YAML file.

The example's Watchtower labels schedule checks every five minutes with no cooldown delay when Watchtower uses container schedules.

```sh
docker compose -f deploy/docker-compose.yaml config
docker compose -f deploy/docker-compose.yaml up -d
```

## Helm

Create a Kubernetes Secret containing the required `PL2O_` keys, then reference its name through `existingSecret`. Do not put credential values in `--set` arguments.

For OTLP receiver credentials and TLS files, see [OTLP authentication and TLS](configuration.md#otlp-authentication-and-tls).

```sh
helm lint charts/polylens2otel
helm template polylens2otel charts/polylens2otel --set existingSecret=polylens2otel-secrets
```
