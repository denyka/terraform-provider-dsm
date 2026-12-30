# terraform-provider-dsm Specification

| Field | Value |
| --- | --- |
| Status | APPROVED by owner, 2026-12-30 |
| Owner | Denys Neichev |
| Scope | The whole `terraform-provider-dsm` repository and the provider it publishes |
| Types | go |
| Hosting | github |

This document is the single source of truth for terraform-provider-dsm: it
states rules and contracts, and wins over code, docs, `CLAUDE.md` and any
conversation.

## 1. Purpose

A Terraform provider for Synology DiskStation Manager (DSM) 7, published on
the Terraform Registry as `denyka/dsm`, for anyone who runs a Synology NAS as
code. It is written from zero, under the MIT licence, and values the data on
the NAS above every feature.

Version 1.0.0 holds ten resources:

| Resource | Manages |
| --- | --- |
| `dsm_certificate` | an imported TLS certificate, and whether it is DSM's default |
| `dsm_reverse_proxy` | one reverse proxy entry |
| `dsm_user` | a local account |
| `dsm_group` | a local group |
| `dsm_shared_folder` | a shared folder |
| `dsm_share_permission` | one principal's permission on one shared folder |
| `dsm_package` | an installed package and whether it runs |
| `dsm_container_project` | a Container Manager project |
| `dsm_firewall` | the firewall switch, active profile and default policies |
| `dsm_firewall_rule` | one rule of a firewall profile |

The rest of DSM follows after 1.0.0, one resource at a time.

### 1.1 Out of scope

- DSM 6 and earlier.
- The NAS's own network settings: an apply that moves the address cannot
  confirm itself, and recovery needs physical access.
- Anything that runs a command on the NAS, scheduled tasks included.
- What DSM offers no API for, such as POSIX modes and owners.

## 2. Principles

1. **Data first.** Where a write could lose data or lock the owner out, the
   provider refuses and says how to allow it.
2. **DSM's answer is not proof.** DSM's API is undocumented and answers
   `success` to writes it ignores. Every write is read back and compared.
3. **Evidence over guesses.** Every request the client sends is described in
   `docs/dsm_api.md` with its evidence grade. A guess is never tried on a
   device: a malformed request can crash DSM's web service.
4. **An empty plan after an apply and after an import.** The one exception
   after an import is a Terraform-only argument (section 5.1). Any other
   argument that DSM does not return is not in the schema.
5. **Clean room.** No code is copied from another provider. A fact learned
   from one is credited in `docs/dsm_api.md`.

## 3. Provider configuration

| Argument | Environment | Rule |
| --- | --- | --- |
| `host` | `DSM_HOST` | the DSM URL; `https` only, unless `allow_http` is true; without a port, the URL scheme's default |
| `username` | `DSM_USERNAME` | a DSM administrator without two-factor sign-in |
| `password` | `DSM_PASSWORD` | sensitive |
| `ca_certificate` | `DSM_CA_CERTIFICATE` | PEM of a certificate authority to trust beside the system's |
| `insecure` | none | skips certificate verification; false by default, warns when true; an error together with `ca_certificate` |
| `allow_http` | none | false by default, warns when true |
| `timeout` | none | the longest one operation may take, not counting the wait for its turn; 10 minutes by default |

An explicit argument wins over the environment. The two switches that weaken
transport have no environment variable, so they are visible in the
configuration.

Two-factor sign-in is not supported. Where DSM asks for a code or enforces it,
the error says so and what to change. The documentation asks for a separate
administrator account with a long random password.

## 4. Client

`internal/client` speaks to DSM and knows nothing of Terraform;
`internal/provider` maps it to resources.

- One session per provider instance, logged out at the end where possible. An
  expired session is renewed once per call. A refused sign-in is never
  retried: DSM's Auto Block could shut the machine out.
- A redirect is never followed: the session id is in the URL and could reach
  another host.
- Writes to one DSM subsystem run one at a time, whatever Terraform's
  parallelism. A code known to mean "busy" is retried with a bounded backoff;
  a permanent refusal is not.
- Some writes restart DSM's web server. For 90 seconds after one, a read that
  fails to connect or meets a crash page is repeated. A write is repeated only
  where no connection was made, so DSM cannot have received it. Where the
  answer to such a write is lost, the client reads what DSM holds and never
  sends it twice.
- A DSM error carries its API, method and code. Code matches on the code,
  never on the message, since a code's meaning differs between APIs.
- "Not found" is returned only where DSM answered and the object was absent.
  A timeout, an expired session or a refusal never removes a resource from
  state.
- An object DSM returns with fields the client does not model keeps those
  fields when it is written back.
- An HTML answer is reported as a crash of DSM's web service.

**Logs and errors.** Requests are logged at debug level. No log and no error
message holds a password, session id, SynoToken, private key or compose
document, nor a URL that carries one.

## 5. Resources

- Every resource supports import, and the plan after an import is empty but for
  the arguments of section 5.1.
- An optional attribute that is unset keeps DSM's value and plans no change.
- A secret is a write-only argument and never in the plan or the state:
  `password_wo`, `private_key_wo` and `compose_yaml_wo`. The provider stores no
  hash of one either.
- `password_wo_version` and `compose_yaml_wo_version` are text; a change sends
  the secret again. The private key has none: it is sent when the certificate
  changes. The documentation warns against a password's hash as its version.
- An unset `password_wo` leaves an existing user's password alone.
- The state is written as soon as DSM has created an object, even when
  reading it back fails.

### 5.1 Terraform-only arguments

DSM does not return the switches `allow_destroy` and `allow_lockout`, the
versions of secrets or, until a recording shows otherwise, the certificate
file. The documentation of each says so. The plan after an import may show
these and nothing else. Applying it:

- a switch changes the state only;
- a certificate or compose document is compared with what DSM reports, and is
  sent only where it differs;
- a value that cannot be compared is sent, and the plan warns of it first.

### 5.2 Destroy

| Resource | Destroy |
| --- | --- |
| `dsm_shared_folder`, `dsm_user`, `dsm_group`, `dsm_container_project`, `dsm_package` | refused unless `allow_destroy = true` is already in state |
| `dsm_certificate` | refused while a DSM service uses it, while it is DSM's default, or where its use cannot be read |
| `dsm_firewall` | leaves the firewall as it is, with a warning |
| the others | deletes the object |

- Replacing an object is refused wherever deleting it would be.
- The plan refuses where Terraform shows the provider the deletion; the apply
  always checks again.
- A refusal names the object and the ways out: set the switch, apply, then
  destroy; a `removed` block with `destroy = false` to keep the object and stop
  managing it; `terraform untaint` after a creation that failed partway.
- Deleting a container project keeps its files. Deleting a package uninstalls
  it.

### 5.3 Firewall

- DSM stores a whole profile. A write reads the profile, changes only what is
  managed and keeps every other rule. A profile or rule the client cannot
  read in full is never written.
- Rule order is the policy. The result depends on the configured priorities
  only, never on the order in which Terraform applies them.
- A change that would block the provider's own connection is refused unless
  `allow_lockout = true`. Switching the firewall on is always explicit.

## 6. Tests

| Level | Where | What |
| --- | --- | --- |
| Unit | `make test`, CI | the client against a fake DSM server that keeps state, including DSM's silent refusals |
| Recordings | a real NAS, read only | DSM's answers, cleaned, become the fake server's fixtures |
| Acceptance | Virtual DSM on Synology hardware | every write except container projects |
| Acceptance | a real NAS | container projects, and a short final check before 1.0.0 |

### 6.1 Safety of a device

These rules hold for every run against a real NAS or a Virtual DSM on it:

1. The owner runs it. No agent or CI job holds a DSM credential or connects
   to a device.
2. No write test runs without a backup of the NAS whose restore was tested,
   and an export of the DSM configuration.
3. The run uses a separate administrator account, disabled between sessions.
4. The test client refuses any write to an object whose name does not start
   with `tfacc_`. The check is in the transport, below every test. A
   certificate and a reverse proxy entry are checked by description, a
   permission by both its folder and its principal. The name of an existing
   object is read from DSM, never taken from the request.
5. Firewall writes, default certificate changes and package changes run on
   Virtual DSM only, where they are the only exceptions to rule 4; the packages
   come from a list in the test code. On a real NAS the test client refuses
   them.
6. Without `TF_ACC` nothing connects. A write test also needs the target
   named as `virtual` or `hardware`; there is no default. The test client
   compares it with the model DSM reports and refuses every write where they
   differ or the model is unclear.

### 6.2 Recordings

The recorder can call read methods only, from a list in the code. Before a
recording is committed, names, addresses, mail addresses, serial numbers,
domains, certificates and paths are replaced, and the owner reviews it. A raw
recording stays under `.dev/`.

## 7. Repository gates

`make lint` and `make test` are the gates; the pre-commit hooks and CI run
the same checks and are never bypassed. The lint job and the Go job are
required before a merge, and both run on documentation changes too.

The Registry documentation under `docs/` is generated from the schemas,
examples and page templates, and the Go job fails when it is stale.

## 8. Release

- A release is a signed `vX.Y.Z` tag that the owner pushes. The release
  workflow builds, signs and publishes it.
- It carries one zip per platform (at least `darwin_arm64`, `linux_amd64` and
  `linux_arm64`), the registry manifest for protocol 6.0, `SHA256SUMS` and
  its detached GPG signature.
- Every file is uploaded to a draft, which is then published: a published
  release is immutable and is never replaced.
- The signing key is an RSA 4096 key used for nothing else. It is held in a
  GitHub environment that needs the owner's approval for each run.

## 9. Deviations from HQ standards

| Template | Form here | Reason |
| --- | --- | --- |
| `_std_go/workflow_go.yml` | without the documentation filter | its job is a required check, and a filtered workflow would leave a documentation change waiting forever |
| `_std_github_actions/workflow_release.yml` | not carried; the provider's own release workflow (section 8) comes before 0.1.0 | the template publishes a release without files, and releases here are immutable, so its first tag would be lost to the Registry |

## 10. Versioning and release

Semantic versioning. Releases are `0.x` until all ten resources of section 1
have passed their acceptance tests on the device section 6.1 allows, and the
owner's own configuration runs all ten on a real NAS with an empty plan
afterwards; that release is 1.0.0. From then on, removing or
renaming a resource or attribute, or changing a default, is a major version.
Release notes come from the changelog.
