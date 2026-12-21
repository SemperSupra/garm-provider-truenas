# Troubleshooting

Symptom-to-action mapping for the errors an operator can actually see. The
provider's errors are deliberately plain-language and fail-closed: a refusal
is the safety system working, not a malfunction. Errors are normalized to
GARM provider errors before they reach GARM's logs, so the text below is
what to search for.

## Configuration and startup

| Error text | Meaning | Action |
| --- | --- | --- |
| `provider mode %q is not supported` | `mode` is neither `mock` nor `truenas`. | Fix `mode` in the configuration file (`configuration.md`). |
| `mock state_file is required` / `mock mode cannot include truenas configuration` | Mock mode is misconfigured. | Set `state_file`; remove the `truenas` object. |
| `truenas configuration is required for truenas mode` / `truenas mode cannot include mock state_file` | TrueNAS mode is misconfigured. | Add the `truenas` object; remove `state_file`. |
| `truenas host and username are required` | `host` or `username` is empty. | Set both. |
| `truenas port %d is invalid` | Port outside 0–65535. | Fix `port`, or omit it for the TrueNAS default. |
| `insecure TLS verification is not permitted for the provider live transport` | `insecure_skip_verify: true` was set. | Remove it. Repair certificate trust on the host or the TrueNAS side instead; the provider will not bypass verification. |
| `truenas backend %q is recognized but not yet implemented/qualified` | `backend` is `container` or `vm`. | Use `apps` (or omit `backend`). Container and VM admission is separate, exact-source work governed in the private development repository. |
| `truenas backend %q is not supported` | Unknown `backend` value. | Use `apps`. |
| `TrueNAS API key environment variable %q is empty` | The variable named by `api_key_env` (default `TRUENAS_API_KEY`) is unset or empty in the provider's environment. | Export the API key in the environment GARM launches the provider with. Never put the key in the configuration file. |
| `configure TrueNAS WebSocket client` / `connect TrueNAS JSON-RPC transport` | The provider could not reach or negotiate with the TrueNAS middleware. | Check host, port, network path, and TLS trust; confirm the TrueNAS API service is up. |

## Lifecycle operations

| Error | Meaning | Action |
| --- | --- | --- |
| `instance not found` (`ErrNotFound`) | The named instance does not exist (never created, or already retired). | None, normally: reconciliation treats absence as the retired end-state. On the delete-enabled path, absence is only accepted after inventory corroboration (see `ErrUnverifiedAbsence`). |
| `instance is active; refusing destructive operation` (`ErrActive`) | A delete/stop was attempted against a running instance. | Wait for the job to finish and the runner to go idle. The provider will not force-delete active work. |
| `instance is not owned by this controller` (`ErrForeign`) | The App with that name belongs to a different controller or site. | Do not delete or adopt it. Reconcile ownership before retrying; a name collision across controllers is an operations incident, not a retry case. |
| `managed instance runtime profile is invalid` (`ErrManagedDrift`) | Native readback does not match the managed profile or the verified snapshot (includes name mismatches and list-to-detail drift). | Fail-closed by design. Inspect the App's actual state on TrueNAS, reconcile the difference, and only then retry. |
| `native App absence is not independently verified` (`ErrUnverifiedAbsence`) | A point lookup missed, and the corroborating inventory was missing, invalid, or incomplete, so absence could not be established. | Retry later. Do not assume the App is deleted; the provider has not concluded either way. |
| `retirement withheld: no qualified generation-bound native delete fence or independent exclusivity/idle guard` (`ErrRetirementWithheld`) | Positive App retirement is not enabled in this public snapshot, or the client in use offers no guarded delete path. | Expected behaviour here: this snapshot cannot enable positive retirement (see `configuration.md`). Do not work around the withhold with manual App deletion. |
| `operation is unsafe for one-job ephemeral runners` (`ErrUnsafeOperation`) | The request conflicts with the fixed one-job ephemeral profile (for example, start/stop semantics the profile does not admit). | Treat as a contract refusal, not a transient failure. |
| `unsupported execution request` (`ErrUnsupported`) | The request is outside the provider's implemented contract. | Check the flavor/profile being requested; only the fixed `truenas-linux-general` profile is supported. |
| `app %q still present after delete` | A delete call returned success but the post-delete readback still finds the App. | Treated as drift. Reconcile manually on TrueNAS before any retry; do not assume retirement completed. |

## Diagnostics

Provider errors are written to stderr and normalized to GARM provider
errors, so a failing call can be localized to configuration, connection, or
the provider operation itself from the error text alone. Program-level
status and open gates are governed in the private development repository;
this document covers only what an operator of this snapshot can see and do.
