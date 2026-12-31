<!-- hq:begin _setup_docs/decisions_index.md -->
# Decision records

Why this repository is built the way it is, and which approaches were rejected or failed, so they are not
proposed again; history and reasons, not rules: `docs/SPEC.md` wins over any record. One record per topic
states the current decision; when it changes, the record is rewritten in place and the replaced choice
moves to its "Rejected or failed" list with its dates.
<!-- hq:end -->

| # | Decision | Status | SPEC |
| --- | --- | --- | --- |
| [0001](0001_provider_from_zero.md) | A new provider written from zero, not a fork: ten resources for 1.0.0 under the names the owner's configuration has, built in order of risk | Accepted (2026-12-30) | §1, §2 |
| [0002](0002_tests_and_devices.md) | Tests: a fake DSM server in CI, read-only recordings of a real NAS as fixtures, Virtual DSM on Synology hardware for writes, the NAS itself for container projects only | Accepted (2026-12-30) | §6, §10 |
| [0003](0003_release_signing.md) | Releases are signed with a dedicated RSA 4096 key behind an approved GitHub environment, and uploaded as a draft before they are published | Accepted (2026-12-30) | §8 |
| [0004](0004_provider_behaviour.md) | How the provider behaves: no two-factor sign-in, write-only secrets, `allow_destroy` in state, Terraform-only arguments after an import, the Go job required | Accepted (2026-12-30) | §3, §4, §5, §7 |
