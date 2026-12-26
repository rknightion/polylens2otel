---
kind: explanation
reader: operator
---

# Security

## Read-only boundaries

Lens mutations are rejected inside `internal/lensclient` before token minting or transport use. The phone client exposes named readers only: GET endpoints and the POST-only `config/get` reader. There is no generic request method.

The exporter never scans a network. A phone target must come from that device's Lens inventory record or from `phone.targets`. When Lens credentials are absent, the exporter contacts only static targets whose keys are 12-hex-digit certificate MAC identities.

## Phone identity

Poly phones use a private issuing CA and are commonly addressed by IP. Chain verification is therefore off by default, with `phone.tls.ca_file` available when the CA is installed. Certificate identity checking is separate and cannot be disabled: the certificate CN must equal the device MAC from Lens before Digest credentials are sent.

When a phone returns a usable Digest challenge, a management operation sends two requests: one unauthenticated request and one authenticated request. If a management read receives a missing or unusable challenge, the exporter makes one more unauthenticated request and uses its challenge if usable. A probe with no challenge reports `auth_failed` without that refresh.

## Credentials

Keep secrets in environment injection or a protected environment file. Don't put them in YAML, Helm `--set` flags, shell history or repository fixtures.

The phone collector needs a local administrator credential. Set a real password; a short factory-style password makes the collector work but leaves the web interface weak.

Policy-derived passwords are redacted under all formatting verbs and excluded from errors, logs and signal attributes.
