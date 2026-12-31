<!-- hq:begin _setup_docs/changelog_header.md.fragment -->
# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/);
the versioning scheme is the one `docs/SPEC.md` states.

## [Unreleased]
<!-- hq:end -->

### Added

- The repository: the specification, the decision records, what is known of DSM's API, and a provider that builds.
- The provider's configuration: address, account, certificate authority, timeout and the two switches that weaken transport.
- `dsm_reverse_proxy`: one reverse proxy entry, with WebSocket, HTTP/2 and HSTS. Import takes its UUID or its description. The plan warns where an entry is at the provider's own address.
- `dsm_certificate`: an imported certificate and whether it is DSM's default. A renewal keeps the id and the services bound to it; the key is never in the state. It is not deleted while it is in use or the default.
- Documentation for the Terraform Registry, with examples.
