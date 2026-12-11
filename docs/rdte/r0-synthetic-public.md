# Public synthetic R0 qualification (2026-12-11)

This directory contains an **independent, public-safe synthetic RDT&E reference**, not a copy of private evaluator, host configuration, deployment knowledge, or private source. The program logic in the provider and all running TrueNAS/GARM infrastructure are unchanged.

The capacity-one evidence model checks seven separately represented observations: controller before/after, GitHub registration service before/after, App before/after and image observation. It tests numeric identity mismatch, missing or stale readbacks, duplicate labels, System versus Custom labels, App/container replacement, capacity drift, image drift and absence of release authority. All examples use fictional repository, runner and container identities and a fabricated digest. No actual GitHub runner is scheduled by the tests.

Run the suite in any Go environment:

```sh
go test -race -count=1 -v ./internal/rdte/r0synthetic
go vet ./internal/rdte/r0synthetic
```

The existing public repository [CI workflow](../../.github/workflows/ci.yml) runs these tests alongside ordinary provider tests on a standard **GitHub-hosted Ubuntu runner** when a pull request is opened. No new workflow permission, secret, self-hosted label, credential, service endpoint, or third-party dependency is added. Public CI also verifies the provider executable, pinned runner image and payload compatibility.

**Claims deliberately excluded:** live TrueNAS state, authenticated source independence, independently witnessed GitHub job assignment, production runner retirement, cryptographic OCI provenance, selected TLS leaf parity, authority to dispatch, or acceptance of any physical appliance. A synthetic `SYNTHETIC_AGREEMENT_NOT_RELEASE_APPROVAL` result is not operational or release approval.

These tests may assist review of later private implementation via separately admitted, constructive evidence reconciliation. They must not be used to publish any protected code, identifiers, private metrics or host traces.
