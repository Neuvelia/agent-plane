# ADR-0091 - The product, command and module are named Tarmind

**Status:** proposed
**Date:** 2026-12-28
**Replaces:** the CLI name in ADR-0032 decision 1

## Context

The code was written under the working name AgentPlane; the product is Tarmind. REL1
requires the rename before the first tag, because an installed command, a bundle id
and names stored on people's machines are expensive to change later. ADR-0032 allows
it only through REL1 and an ADR. On 2026-12-28 nobody outside the project used the
product, so old names need no support.

## Decision

1. **Command and module.** The binary is `tarmind`, built from `cmd/tarmind`. The Go
   module is `github.com/Neuvelia/tarmind`, so that `go install` can work once the
   repository has that name.
2. **Environment.** Every `AGENTPLANE_*` variable becomes `TARMIND_*`. The engine
   sets and reserves only `TARMIND_ATTEMPT`. REL1 planned to set the old name as well
   for one release; that is dropped.
3. **Names stored in a repository.** The run store defaults to `.tarmind/runs`, refs
   are written and accepted only under `refs/tarmind/`, worktrees are named
   `tarmind-...`, and the engine commits as `tarmind`.
4. **Desktop.** The package is `tarmind-desktop`, which also names the `userData`
   directory. The app is Tarmind, the bridge is `window.tarmind`, and `localStorage`
   keys start with `tarmind.`. The bundle id stays `run.tarmind.desktop`.
5. **No aliases, no migration, no notice.** Old settings, runs, refs and variables are
   not read. Event and graph schema versions do not change.
6. **History keeps its words.** ADRs before this one, validation records, audits,
   plans, the original roadmap text and experiment logs are not rewritten;
   instructions for validations not run yet are. A test in `internal/archtest` fails
   when the old name appears anywhere else. Until an owner updates the macOS package
   job, the test also skips `.github/workflows/ci.yml` (#500).
7. `TARMIND_CODEX_BIN` is only renamed here. Removing this deprecated fallback changes
   behavior and is a separate change under F2.14.

## Alternatives considered

### Keep reading the old names for one release

Pros:

- runs, settings and scripts made before the rename keep working.

Cons:

- two names in validators, reserved variables and cleanup, for data nobody has.

### Keep `refs/agentplane/` as an internal name

Pros:

- old event logs stay readable.

Cons:

- the old name stays visible in every user's Git repository for good.

### A bare module path `tarmind`

Pros:

- shorter imports.

Cons:

- `go install` cannot fetch it, and a path without a dot can collide with the
  standard library.

## Consequences

### Positive

- One name everywhere before anyone depends on the old one.

### Negative / trade-offs

- Developers' existing desktop settings start empty, including the list of variables
  to redact, and must be set again.
- Runs recorded before the rename with `isolation: worktree` no longer validate, and
  their refs and worktrees are not cleaned up by the engine.
- Branches opened before the rename conflict with it.

## Compatibility and migration

Graph files do not change, except that a Shell script reading `$AGENTPLANE_ATTEMPT`
must read `$TARMIND_ATTEMPT`. The API routes and all schema versions are unchanged.

## Validation

The full checks and the desktop end-to-end test pass under the new name, and the
guard test finds no old name outside the listed records.
