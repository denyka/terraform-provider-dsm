# CLAUDE.md

terraform-provider-dsm: a Terraform provider for Synology DSM, published as
`denyka/dsm`; this file only points.

## Where things are

| Need | Location |
| --- | --- |
| The specification: every rule | `docs/SPEC.md` |
| Why a rule is what it is, and what was tried and failed | `_decisions/INDEX.md` |
| What is known of DSM's API, with its evidence | `docs/dsm_api.md` |
| Where the work stands and what comes next (local, never tracked) | `.dev/handoff.md` |
| What the project does and how to use it | `README.md` |
| Checks | `make lint`, `make test`; `make help` lists every target |
| Contribution rules | `CONTRIBUTING.md` |
| Security policy | `SECURITY.md` |

## Critical rules

- **The NAS is in production and holds sensitive data.** Claude never
  connects to a DSM, never asks for or reads a DSM credential, and never runs
  a test with `TF_ACC` set. The owner runs every session (SPEC 6.1).
- **This repository is public.** No real name of a user, share, host, domain
  or container, no address, serial number or raw DSM answer enters a tracked
  file, a commit message or a pull request. Such things stay in `.dev/`.
- No code is copied from another provider, and none is opened to be
  paraphrased. A fact about DSM's API goes to `docs/dsm_api.md` with its
  source and grade.
- Before proposing a change, read `_decisions/INDEX.md`: an approach a
  record lists as rejected or failed comes back only with what changed. A
  SPEC change is a diff the owner approves first; its commit precedes the
  implementation.
- When Claude declines, rejects, amends or proposes something, it gives its
  recommendation and the alternatives, each with its trade-off; the owner
  chooses, and Claude acts on that choice.
- Never bypass pre-commit or commit signing; a red hook is fixed, not skipped.
- The gate runs bare and alone: `make lint`, `make test`,
  `bash tests/<suite>.sh`, `git commit -F <file>`, and so do `git switch`,
  `git checkout`, `git stash`, `git merge` and `git rebase`. A pipe, a
  redirect, a chain or a `cd` in front keeps it inside the sandbox, where it
  fails.
- A command with a loop, nested quoting or more than about three steps is a
  script in `.tmp/`, written with the edit tool, run by name and deleted
  afterwards. Gate commands still run bare, and a script never contains a
  command that is denied.
- No hard-coded values: a value an operator may choose, that differs between
  systems, or that is used in several places has one named source. A copy
  that must exist gets a check that the copies agree.
- Local changes and local commits only. Push, pull request, tag and release
  are the owner's actions.
- Commits, tags, pull requests and release notes carry no AI attribution:
  no `Co-Authored-By` trailer, no generated-by line.
- Secrets never enter the repository, a log or a command argument. Class S
  paths (keys, keyrings, tokens, `.env` files, `settings.local.json`,
  Terraform state and variables) are never read, printed or copied.
- No memory: nothing is written to auto memory or to a memory file. Durable
  knowledge goes to the SPEC, a decision record, `docs/` or a skill.
- `CHANGELOG.md` gains an `[Unreleased]` line for every user-visible change.

## Model triage

| Model | Use for |
| --- | --- |
| opus or fable | architecture, the firewall and cross-cutting changes |
| sonnet | features, fixes, tests, reviews |
| haiku | typo, comment and single-line lint fixes |
