# 0003. Releases are signed with a key of their own

- Status: Accepted (2026-12-30)
- SPEC: §8

## Context

The Terraform Registry needs each release's checksums signed with a GPG key, and accepts RSA and DSA keys only.
GitHub's immutable releases are on for this repository.

## Decision

- A dedicated RSA 4096 key, held in a GitHub environment that needs the owner's approval for each run.
- The workflow uploads every file to a draft release and publishes it last.

## Rejected or failed

- **The owner's personal GPG key.** It is Ed25519, which the Registry refuses, and it is worth too much to put
  in CI.
- **Signing by hand on a laptop.** Each release would depend on one machine and its state.
- **HQ's release template.** It publishes a release without files, which could then never be completed.

## Consequences

- The key's public half is registered with the Registry before the first release.
- Tags and commits stay signed with the owner's personal key; the two are independent.
- A failed release is followed by a new version, never by a replaced file.
