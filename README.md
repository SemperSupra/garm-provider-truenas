# GARM Provider for TrueNAS

Public source repository for a GARM external provider that **realizes** ephemeral GitHub Actions runners as TrueNAS workloads through the supported TrueNAS API.

This repository is deliberately public and inspectable. It contains sanitized provider source, public API/contracts, ordinary tests, mocked TrueNAS integration tests, and documentation.

It is **not** the normal development authority. Authoritative development occurs in `SemperSupra/garm-provider-truenas-private`, and public candidates are projected constructively from reviewed immutable private candidates.

Canonical cross-project terminology is defined in `SemperSupra/truenas-app-foundry/docs/terminology.md`. In provider documentation, **runtime realization** means actual TrueNAS App creation/startup; **materialization** is reserved for the broader Foundry source-rendering → target-lowering pipeline.

`garm-provider-truenas` is an **additive external provider extension** to GARM. The eventual GARM TrueNAS controller package is a general GARM appliance that should preserve upstream providers; this repository owns only the TrueNAS Apps/current, Containers/future, and VMs/future realization backends. GARM Scale Sets, webhook Pools, entity/credential semantics, and GitHub plan policy remain above the provider boundary. See `docs/appliance-boundary.md` and `SemperSupra/truenas-app-foundry/docs/garm-appliance-architecture.md`.

## Status

What this snapshot is, in plain words:

- **Implemented:** the Apps backend and the GARM external-provider contract
  in this tree, covered by the public CI described below.
- **Qualified, on private evidence:** capacity-one real TrueNAS
  hardware-in-loop runtime realization and the first bounded private pilot
  rest on separately governed private evidence that cannot be inspected
  from this repository. Public CI does not prove them (see the MVP section).
- **Withheld by design:** positive App retirement. This snapshot cannot
  enable it; delete operations fail closed with `ErrRetirementWithheld`
  (see `docs/configuration.md` and `docs/troubleshooting.md`).
- **Not implemented:** the Containers and VM backends. The provider's
  configuration validation recognizes and rejects them; the profiles in
  `docs/` are source/static compatibility documents, not support claims.
- **Not yet existing:** releases. This repository has no releases or tags;
  nothing here is a released artifact.
- **Provenance:** public source is projected constructively from reviewed
  private candidates. The projection record (candidate and date for each
  projection) is maintained in the private development repository. This
  documentation was last reconciled against private development main
  `99437f39` on 2026-12-21.

## Documentation

- `docs/configuration.md` — the provider configuration contract, with
  examples.
- `docs/troubleshooting.md` — error text → meaning → operator action.
- `docs/architecture.md` — runtime backends and contracts.
- `docs/appliance-boundary.md` — what belongs to the provider, to GARM, and
  to the site.
- `docs/callback-host-gateway.md` — the callback host-gateway policy.
- `docs/three-runtime-backends.md` — the three-backend decision record
  (historical sequencing language; not operational admission).
- `docs/container-v1-26-beta3.md`, `docs/vm-v1-classic.md` — future-backend
  compatibility profiles (source/static only).
- `docs/rdte/r0-synthetic-public.md` — the synthetic public RDTE note,
  including the claims deliberately excluded from it.

Terms used across these documents: **runtime realization** — actual
creation/management of a runner workload on a TrueNAS target;
**materialization** — the broader Foundry source-rendering →
target-lowering pipeline; **Stage 5 HIL** — physical hardware-in-loop
qualification on a real appliance; **inner-oracle** — the nested synthetic
verification environment used before physical runs; **Gate E** — the real
one-job/JIT admission gate; **Gate F** — the GARM end-to-end admission
gate; **B0–B5** — the staged container-backend qualification rows;
**R0** — the synthetic public RDTE tier.

## License

No license has been granted for this source yet. Until a LICENSE file
appears in this repository, the source is all-rights-reserved: public
visibility is for inspection and evaluation, not reuse. This is a pending
owner decision, stated plainly so the silence is not mistaken for
permission.

## MVP

The supported path is intentionally narrow:

- GARM external-provider contract;
- Linux/x86-64 only;
- one approved `truenas-linux-general` execution profile;
- one ephemeral TrueNAS Custom App per job;
- fixed pinned runtime image and exact checksummed official GitHub runner tool contract;
- container-native JIT bootstrap with credential bytes isolated on a `noexec` tmpfs;
- no host Docker socket, host mounts, or privileged mode;
- provider-side ownership, resource ceilings, idempotency, reconciliation, and safe-retirement checks;
- public CI on GitHub-hosted runners covering formatting, module integrity, vet, race tests, build, mocked GARM/TrueNAS behavior, and a real Docker smoke of the pinned image plus verified runner payload and Node 24;
- capacity-one real TrueNAS hardware-in-loop runtime realization and the first bounded private pilot are qualified through separately governed private evidence; routine capacity above one still requires distinct concurrency HIL and remains unqualified.

Public CI proves the generic provider and container/bootstrap contract. It does not, by itself, claim real TrueNAS runtime realization, networking, App lifecycle timing, GitHub runner registration, target-host cleanup, or scale-set reliability. Capacity-one claims come from separate private HIL; broader capacity/concurrency claims require their own private evidence.

The provider is a native TrueNAS runtime-realization component, not the general Foundry source materializer and not a multi-runtime target-lowering adapter. Future Foundry targets require separate adapters and qualification.

Public workflows must not receive credentials that can read private repositories or access a private TrueNAS host.
