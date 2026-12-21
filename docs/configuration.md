# Provider configuration

This document is the operator-facing contract for the provider's JSON
configuration file, as projected in this public snapshot. It is checked
against the configuration struct in
`cmd/garm-provider-truenas/garm_provider.go`; if the two ever disagree, the
code governs and this document is the defect.

One deliberate omission: the private development contract additionally
defines `allow_apps_delete` (guarded positive App retirement). That field is
withheld from this public snapshot, so no configuration in this tree can
enable positive retirement — App deletion here always fails closed with
`ErrRetirementWithheld`. See `troubleshooting.md`.

## How the provider receives configuration

The provider is a standard GARM external-provider executable. GARM starts it
for each provider call and hands it, through the `garm-provider-common`
execution environment, the path of this configuration file and the GARM
controller ID. Register the executable as an external provider in GARM and
point that registration at the JSON file described here. The provider holds
no other configuration surface: no flags, no config directory, and exactly
one environment variable (the API key, below).

## File format

JSON, one object:

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `mode` | string | always | `mock` or `truenas`. Any other value is rejected (`provider mode %q is not supported`). |
| `state_file` | string | `mock` only | Path of the mock backend's state file. Forbidden in `truenas` mode. |
| `truenas` | object | `truenas` only | TrueNAS connection and backend selection. Forbidden in `mock` mode. |

### `truenas` object

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `host` | string | — (required) | TrueNAS host (name or address) the provider connects to. |
| `username` | string | — (required) | TrueNAS user the provider authenticates as. |
| `api_key_env` | string | `TRUENAS_API_KEY` | **Name** of the environment variable holding the TrueNAS API key. The key itself never appears in this file. The variable must be set and non-empty in the environment GARM launches the provider with, or startup fails. |
| `backend` | string | `apps` | Runtime backend. `apps` is the only implemented and qualified backend. `container` and `vm` are recognized but rejected as not yet implemented/qualified; any other value is rejected as not supported. |
| `port` | int | `0` (TrueNAS default) | Middleware port. Must be within 0–65535. |
| `insecure_skip_verify` | bool | `false` | Must remain `false`. Setting it `true` is rejected at startup: insecure TLS verification is not permitted for the provider live transport. Fix certificate trust instead. |
| `callback_host_gateway` | bool | `false` | Enables the callback host-gateway policy for managed Apps. See `callback-host-gateway.md`. |
| `vm_seed_parent` | string | — | Reserved for the future VM backend profile. The VM backend is not admitted, so this field currently has no effect. |

## Examples

Mock mode (local development and tests; no TrueNAS contact):

```json
{
  "mode": "mock",
  "state_file": "/var/lib/garm-provider-truenas/mock-state.json"
}
```

TrueNAS mode, Apps backend (the only qualified path):

```json
{
  "mode": "truenas",
  "truenas": {
    "host": "truenas.example.internal",
    "username": "garm-provider",
    "api_key_env": "TRUENAS_API_KEY",
    "backend": "apps",
    "callback_host_gateway": false
  }
}
```

with `TRUENAS_API_KEY` present in the provider's environment.

## Validation behaviour

Configuration is validated before any TrueNAS contact, and every rejection
is a plain-language error (for example `mock state_file is required`,
`truenas host and username are required`, `truenas port %d is invalid`).
The full symptom-to-action mapping is in `troubleshooting.md`.
