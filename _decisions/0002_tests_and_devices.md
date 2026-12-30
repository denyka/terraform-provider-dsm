# 0002. Tests: a fake server in CI, Virtual DSM for writes, a real NAS as little as possible

- Status: Accepted (2026-12-30)
- SPEC: §6, §10

## Context

The only NAS available holds data that matters. DSM answers `success` to writes it ignores, so tests without a
real DSM prove little; tests on the NAS can lose data or access.

## Decision

- CI runs against a fake DSM server that keeps state and copies DSM's known faults.
- `make test` runs a real Terraform against that fake server, with HashiCorp's `terraform-plugin-testing`. It
  needs no `TF_ACC`, and the tests stop if it is set. CI downloads the lowest supported version.
- Read-only recordings of a real NAS, cleaned, become its fixtures.
- Writes are tested on Virtual DSM, which runs on the NAS. Container projects are the exception: Container
  Manager does not run there, so they are tested on the NAS with `tfacc_*` objects only.
- The device rules of SPEC §6.1 apply to both, because a Virtual DSM shares the NAS's disks and memory.
- The test client compares the declared target with the model DSM reports, so that a wrong address never sends
  a firewall test to the NAS. How a Virtual DSM reports itself needs a recording first.
- 1.0.0 needs the acceptance tests and the owner's own configuration on all ten resources. The first firewall
  write on a real NAS is therefore a reviewed apply, not a test.

## Rejected or failed

- **All acceptance tests on the NAS.** A firewall or default certificate mistake cuts off access to it.
- **1.0.0 on tests alone.** It would call a firewall resource stable that never ran on real hardware.
- **Virtual DSM on GitHub's runners.** Its licence allows it on Synology hardware only.
- **A harness of our own instead of Terraform.** It has no dependency, but it repeats our assumptions about
  Terraform; only Terraform shows that a plan is empty.
- **Unit tests alone.** They repeat the client's own assumptions about DSM.

## Consequences

- Acceptance tests run when the owner runs them, not on every pull request.
- A resource reaches a release only after its recordings and its acceptance run.
- 1.0.0 waits until the owner's configuration has moved completely.
