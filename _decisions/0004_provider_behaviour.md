# 0004. How the provider signs in, takes secrets, deletes and imports

- Status: Accepted (2026-12-30)
- SPEC: §3, §4, §5, §7

## Context

The provider holds an administrator's password and manages data that a mistake can destroy. Several of its
arguments exist only in Terraform, so DSM cannot return them, and an import cannot fill them in.

## Decision

- **Connection.** `https` unless `allow_http` is set, the port of the URL, no redirect followed, and one
  `timeout` per operation, since a project's build can take minutes. It starts when the operation gets its turn.
- **Sign-in.** An account without two-factor sign-in. A refused sign-in is never retried. The
  password goes in the body of a POST.
- **Secrets.** Write-only arguments, which need Terraform 1.11. Their versions are text, so that a whole
  SHA-256 fits. The private key has no version: a new key always comes with a new certificate.
- **Destroy.** `allow_destroy`, already in state, for shared folders, users, groups, packages and container
  projects. A certificate is kept while it is in use, is the default, or its use cannot be read.
- **Import.** The plan may show Terraform-only arguments. Applying them writes to DSM only where DSM differs
  or cannot be compared.
- **Checks.** The Go job is required before a merge and runs on every change, documentation included.

## Rejected or failed

- **No `allow_http` at all.** It shuts out a NAS that serves HTTP only; the switch is off by default and warns.
- **A `timeout` that includes the wait for other writes.** Parallel changes would fail for no fault of their own:
  one slow build uses up the time of those behind it.
- **Sign-in as a GET**, the form Synology documents (replaced 2026-12-30). It puts the password in the URL,
  which DSM's web server may log.
- **A trusted device id for two-factor sign-in.** It is a second long-lived secret, usually stored beside the
  password. It can be added later as an optional argument.
- **A one-time code as an argument.** Plan and apply each sign in, so each run could need a fresh code.
- **Ordinary sensitive arguments, alone or beside the write-only ones.** They keep secrets in state as plain
  text.
- **Never deleting the protected types.** Tests could not clean up, and `destroy` would not do what it says.
- **A strictly empty plan after an import.** Every import would take two steps, and a certificate would still
  need an exception.
- **Always sending after an import.** It restarts DSM's web server and can restart every container project.
- **A required check with a documentation filter.** GitHub leaves the check of a filtered workflow pending. A
  second workflow that reports success under the same name can turn green without a test.

## Consequences

- The password alone protects the provider's account, so the documentation asks for a separate account and a
  long random password.
- A password changed in DSM is not noticed.
- How often an import can compare instead of send depends on what the recordings show DSM returns.
- A new vulnerability in a dependency can block every merge until the dependency is updated.
