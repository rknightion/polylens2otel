---
kind: reference
reader: contributor
---

# Verification

Verify a downloaded binary archive before running it. This page also records
retrieval proof from the configured Grafana Cloud backends: a configured
exporter or a successful write does not prove that data can be queried back.

## Release binaries

From the [GitHub release](https://github.com/rknightion/polylens2otel/releases),
download your platform archive, `polylens2otel_<version>_SHA256SUMS`, and
`polylens2otel_<version>_SHA256SUMS.sigstore.json` into an empty directory.
Use the release version without the leading `v`. For assets published by the
stable release workflow, use the full commit SHA pinned for `binaries.yml` in
`.github/workflows/release-please.yml` at the release tag. For a release
candidate, use the `binaries.yml` pin in `.github/workflows/auto-rc.yml` at
the `main` revision that ran `auto-rc`. It can differ from the tagged commit.
For assets rebuilt from `main`, use the pin in
`.github/workflows/release-assets.yml` at the commit that ran the rebuild.
Do not take the expected signer SHA from the bundle itself.

From the download directory, verify the manifest with Cosign v3, then check
the archive against it. The certificate names the shared release workflow, so
also check the calling repository and branch.

```bash
version='<version>'
workflow_sha='<binaries-workflow-sha>'
manifest="polylens2otel_${version}_SHA256SUMS"

cosign verify-blob \
  --bundle "${manifest}.sigstore.json" \
  --certificate-identity "https://github.com/rknightion/.github/.github/workflows/binaries.yml@${workflow_sha}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-github-workflow-repository rknightion/polylens2otel \
  --certificate-github-workflow-ref refs/heads/main \
  "$manifest" &&
  sha256sum --check --ignore-missing "$manifest"
```

On macOS, use `shasum -a 256 --check --ignore-missing "$manifest"` in place of
`sha256sum`. Extract the archive only if Cosign prints `Verified OK` and the
checksum check reports `OK` for your archive. The separate SLSA provenance
attachment is unchanged.

## Traces

On 2026-08-12, a 24-hour Tempo search for
`resource.service.name = "polylens2otel"` returned this trace:

```json
{
  "traceID": "5699f6f660f2df338bbeb3b21dfc638c",
  "rootServiceName": "polylens2otel",
  "rootTraceName": "collector.phone.lines",
  "durationMs": 3829
}
```

Fetching that trace by ID returned `service.version` `0.1.0`, one
`collector.phone.lines` parent span, and twelve `http.client.request` child
spans. This proves an emitted trace was stored and retrieved; it is not inferred
from exporter logs.

## Profiles

On 2026-08-12, a 24-hour Pyroscope query for
`{service_name="polylens2otel"}` and profile type
`process_cpu:cpu:nanoseconds:cpu:nanoseconds` returned a non-empty flame graph:

```json
{
  "total": "27980000000",
  "maxSelf": "5650000000"
}
```

The returned frames included
`github.com/rknightion/polylens2otel/internal/collector.(*Scheduler).loop` and
`github.com/grafana/pyroscope-go.(*Session).takeSnapshots`. A profile exemplar
for the same selector reported `service_name=polylens2otel` and Go runtime
`go1.26.5`. This proves a profile was stored and queried back.
