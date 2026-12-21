# Three TrueNAS runtime backends for GARM

> **Status note:** this document preserves an architectural decision record,
> including historical sequencing language. It is not operational admission
> and does not by itself establish qualification status: the only backend
> this snapshot's configuration accepts is `apps` (`container` and `vm` are
> rejected by the provider's own validation), and qualification claims rest
> on separately governed private evidence that cannot be inspected from
> this repository. For what public CI does and does not prove, see the
> README's Status section.

## Decision

The GARM TrueNAS integration will be designed around **one external-provider package with three independently qualified runtime-realization backends**:

1. **Apps backend** — TrueNAS Apps / Custom App / Docker Compose realization. This is the current implementation and the only backend in Stage 5 HIL.
2. **Containers backend** — future TrueNAS-managed Linux system-container realization through the supported middleware Container/Instances API for the exact target release.
3. **VM backend** — future TrueNAS-managed virtual-machine realization through the supported `vm.*` middleware API for the exact target release.

The backends share GARM protocol handling and common TrueNAS integration infrastructure where semantics are genuinely common, but they are not interchangeable implementations of the same runtime.

## Packaging model

The eventual GARM TrueNAS App should package:

```text
GARM TrueNAS App
├── GARM controller
├── /opt/garm/providers.d/garm-provider-truenas
├── persistent GARM/provider configuration and controller state
└── backend-specific provider configuration
     ├── truenas-apps.toml
     ├── truenas-containers.toml
     └── truenas-vms.toml
```

Upstream GARM external providers are local executables. The TrueNAS provider binary therefore belongs in the same controller App/container filesystem as GARM. A separate provider App would not satisfy the stock external-provider interface without changing GARM.

The same executable may be declared to GARM multiple times with different provider names/config files:

```toml
[[provider]]
name = "truenas-apps"
provider_type = "external"
[provider.external]
provider_executable = "/opt/garm/providers.d/garm-provider-truenas"
config_file = "/etc/garm/providers/truenas-apps.toml"

[[provider]]
name = "truenas-containers"
provider_type = "external"
[provider.external]
provider_executable = "/opt/garm/providers.d/garm-provider-truenas"
config_file = "/etc/garm/providers/truenas-containers.toml"

[[provider]]
name = "truenas-vms"
provider_type = "external"
[provider.external]
provider_executable = "/opt/garm/providers.d/garm-provider-truenas"
config_file = "/etc/garm/providers/truenas-vms.toml"
```

This preserves normal GARM semantics: each runtime can have independent pools/scale sets, priorities, max runners, bootstrap timeouts, provider execution timeouts, images, flavors, and extra specs.

## Backend model

Conceptually the provider should evolve toward a shared core plus backend-specific adapters:

```text
cmd/garm-provider-truenas
│
├── GARM external-provider contract
├── TrueNAS versioned JSON-RPC transport
├── release/capability discovery
├── ownership and reconciliation
├── common runner-tool/bootstrap helpers
└── runtime backend
     ├── apps
     ├── container
     └── vm
```

A future internal interface may resemble:

```go
type RuntimeBackend interface {
    ValidateProfile(...)
    Create(...)
    Get(...)
    List(...)
    Start(...)
    Stop(...)
    Delete(...)
    Reconcile(...)
    Capabilities(...)
}
```

This is an architectural direction, not a request to refactor the current Apps implementation before Stage 5 HIL.

## Backend characteristics

| Backend | TrueNAS control surface | Isolation / behavior | Intended use |
| --- | --- | --- | --- |
| Apps | `app.*`, Custom App, Docker Compose | OCI container; shared host kernel; fastest realization | trusted/simple Linux Actions workloads |
| Containers | release-specific TrueNAS Container/Instances middleware API | Linux system container; shared kernel but more machine-like userspace | general Linux runner workloads requiring a fuller OS environment |
| VMs | release-specific `vm.*` middleware API | hardware virtualization; full guest kernel | strongest isolation, Docker/systemd/kernel-sensitive workloads, future Windows/GPU candidates |

The provider must use supported middleware APIs. It must not bypass TrueNAS ownership by talking directly to Docker, Incus/LXC, libvirt, or qemu merely because those technologies exist underneath the middleware.

## Capability ladder

The three backends are not substitutes with equal semantics. Qualification should expose explicit capabilities.

### Apps

Potential baseline capabilities:
- shell/script jobs;
- JavaScript/Node actions;
- composite actions;
- normal compiler/build/test jobs that fit the fixed container security envelope.

Do not claim Docker container actions, privileged workloads, nested Docker, or host integration under the current fixed Apps profile.

### Containers

Potential future capabilities:
- fuller Linux userspace;
- package installation;
- service-oriented workloads where supported by the exact system-container profile;
- broader toolchain compatibility than the single App container.

Nested Docker/container-engine support must be separately researched and HIL-qualified; it is not assumed.

### VMs

Potential future capabilities:
- full guest kernel and systemd;
- conventional Docker daemon/container actions;
- stronger workload isolation;
- kernel-sensitive tooling;
- future Windows profiles;
- future GPU/device passthrough profiles.

Windows, GPU, and Docker-capable profiles require separate qualification evidence.

### VM bootstrap storage contract

The initial VM profile uses a source-bound NoCloud seed path rather than an
unqualified guest-agent or host-shell shortcut:

1. create a provider-owned per-runner child dataset through `pool.dataset.create`;
2. upload the generated NoCloud ISO through the public `filesystem.put` job;
3. attach it as a `vm.device` CDROM and independently read back the device;
4. start the VM once;
5. retain the seed while the VM is active, because supported `vm.device.delete`
   rejects device removal from an active VM;
6. on retirement, stop the VM, delete the owned CDROM device, delete the seed
   dataset, verify device/dataset absence, then delete the VM and cloned boot
   ZVOL.

This deliberately rejects an earlier mock-only assumption that bootstrap media
could be detached live after guest consumption. The seed contains bootstrap
credentials, so the runtime qualification must also prove bounded ownership,
non-world-readable storage, no foreign adoption, and final zero residue. Source
support for these methods is not itself a runtime PASS.

## Qualified flavors, not arbitrary knobs

GARM's provider-neutral abstraction already gives us `image`, `flavor`, `extra_specs`, `max_runners`, priorities, and bootstrap timeout. The TrueNAS provider should expose **qualified execution profiles**, not arbitrary raw CPU/RAM/security passthrough.

Candidate naming:

```text
truenas-app-linux-small
truenas-app-linux-general

truenas-container-linux-small
truenas-container-linux-general
truenas-container-linux-heavy

truenas-vm-linux-small
truenas-vm-linux-general
truenas-vm-linux-heavy
truenas-vm-linux-docker

future only:
truenas-vm-windows
truenas-vm-gpu
```

The current `truenas-linux-general` Apps profile remains the MVP compatibility name until a deliberate migration is designed. Do not rename the active Stage 5 profile merely to align future naming.

## TrueNAS release compatibility

Runtime availability and API semantics have changed across TrueNAS releases, especially in the 25.04 family. Each backend therefore requires an exact compatibility profile tied to an observed TrueNAS release and upstream middleware identity.

The compatibility profile must record at minimum:
- TrueNAS release/version;
- middleware ref/commit;
- API methods and schemas relied upon;
- lifecycle state model;
- resource/admission behavior;
- image/storage/network behavior;
- bootstrap mechanism;
- deletion/cleanup semantics;
- known unsupported capabilities;
- HIL evidence.

Do not infer that all 25.04.x releases provide equivalent Container or VM behavior. In particular, do not spend implementation effort supporting transitional VM-via-Instances behavior merely for compatibility if the target release provides the classic `vm.*` API.

## GARM timing and capacity

Each GARM provider definition may use independent `exec_timeout_seconds`, pools/scale sets, `max_runners`, priorities, and `runner_bootstrap_timeout`. That is desirable because the three TrueNAS runtimes have materially different realization latency and capacity cost.

Do not use one timeout profile for all backends. Each compatibility/qualification profile should establish measured timing envelopes and leave nested deadline headroom:

```text
backend operation deadline
    < provider command deadline
    < GARM external-provider exec timeout
    < runner bootstrap timeout
```

Operation-specific timeouts belong inside the provider because GARM's `exec_timeout_seconds` is provider-wide.

## Relationship to existing GARM providers

Use existing providers as behavioral references:

- `cloudbase/garm-provider-lxd`: strongest reference for local container/VM duality, ownership tags, image/flavor/profile semantics, cloud-init bootstrap, async operations, and lifecycle reconciliation.
- Kubernetes provider: useful reference for ephemeral container workload semantics.
- OpenStack/AWS/Azure/GCP/OCI: useful references for VM lifecycle, asynchronous operations, eventual consistency, fault normalization, and cleanup.

`garm-provider-lxd` is AGPL-3.0 and uses LXD-specific transport/data models. Reuse architecture and behavior as a reference; do not copy/fork it wholesale into the TrueNAS provider without an explicit licensing decision.

## Exact-version driver strategy

The provider backend identity is stable, but the supported TrueNAS middleware control surface is release-specific.

| Backend | 25.04.1 | 25.04.2.6 | 25.10.7 | 26.0.0-BETA.3 |
| --- | --- | --- | --- | --- |
| Apps | `app.*` | `app.*` | `app.*` | `app.*` |
| Containers | `virt.instance` / CONTAINER | `virt.instance` / CONTAINER | `virt.instance` / CONTAINER | `container.*` |
| VM | transitional `virt.instance` / not initially admitted | `vm.*` | `vm.*` | `vm.*` |

This is a driver mapping, not a support claim. Source/API presence never substitutes for an exact runtime receipt.

The machine-readable authority is `internal/truenasstore/testdata/runtime-backend-target-matrix.json`. It is intentionally fail-closed: new targets/backends or OPEN cells cannot silently inherit support.

## Sequencing

The sequence below is the standing plan; the completion state of each step is governed in the private development repository and is not established by this document. The next sequence is:

1. Preserve Apps as the reference baseline and keep its exact-version receipts regression-locked.
2. Complete the GARM controller App generic Foundry F0-F5 matrix independently of provider backend work.
3. Implement the Containers backend against first-class `container.*` on 26, then qualify the 25.x `virt.instance` container driver separately.
4. Implement the VM backend against classic `vm.*` on 25.04.2.6+; keep 25.04.1 VM outside the initial admission envelope.
5. Give each materially different backend driver one real capacity-one GitHub/JIT job HIL after its public/nested qualification.
6. Add stronger profiles such as VM+Docker only after the ordinary VM profile passes.
7. Use normal GARM provider definitions/pools/Scale Sets for cross-runtime placement; do not add provider-internal scheduling.

GARM can already model these as separate provider definitions and pools/scale sets. We do not need to modify GARM core merely to support three TrueNAS runtimes.

## Current non-claims

- Apps is implemented and exact-version provider-compatible; current physical readiness is a separate operational state.
- Containers is not yet implemented or runtime-qualified.
- VMs are not yet implemented or runtime-qualified.
- 25.04.1 VM is deliberately not admitted on the initial classic-VM implementation path.
- No automatic backend fallback/selection is implemented in the provider.
- No nested-Docker/container-action, Windows, or GPU profile is qualified.

Tracking:
- architecture authority: `SemperSupra/garm-provider-truenas-private#13`
- public projection: `SemperSupra/garm-provider-truenas#12`
- Containers future stage: `SemperSupra/garm-provider-truenas-private#14`
- VM future stage: `SemperSupra/garm-provider-truenas-private#15`
