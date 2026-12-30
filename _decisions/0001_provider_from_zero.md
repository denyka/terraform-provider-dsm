# 0001. A new provider, written from zero

- Status: Accepted (2026-12-30)
- SPEC: §1, §2

## Context

The owner's NAS runs on `batonogov/synology-dsm`. Using it on DSM 7.4.1 found eleven gaps: attributes that
never converge, account writes that fail in parallel, and firewall rules and certificate bindings that cannot
be read back. The provider holds an administrator's password and is essentially one person's work.

## Decision

- A new public provider, `denyka/dsm`, under MIT. No code is copied from another provider. What was learned
  from one is credited in [dsm_api.md](../docs/dsm_api.md).
- 1.0.0 is the ten resources the owner uses, under the names the owner's configuration already has
  (`dsm_*`); the rest of DSM follows.
- They are built in order of risk: certificate and reverse proxy, then accounts and shared folders, then
  packages and container projects, and the firewall last.

## Rejected or failed

- **A fork.** It inherits a design and about 12,000 lines for these ten resources, over a third of them the
  firewall.
- **Fixes sent upstream.** They depend on one maintainer's time, and an administrator's password stays with
  code the owner does not control.
- **`synology-community/synology`.** It had no certificate, reverse proxy, firewall, shared folder or user
  resource (2026-12-30).
- **`smiron/synology`.** A fork created on 2026-12-19; no firewall rule resource was found.

## Consequences

- The project maintains a client for an undocumented API. A DSM update may break it.
- Another provider with the same `dsm_*` names needs another local name while both are configured, and each
  resource then names its provider.
