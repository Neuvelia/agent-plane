# ADR-0092 - The product, command and module are named Tarmind

**Status:** accepted (owner, 2026-12-29)
**Date:** 2026-12-28
**Replaces:** the CLI name in ADR-0032 decision 1
**Amends:** ADR-0025 decision 4 and ADR-0060 (decision 7 below removes the environment
fallback for the Codex program)

## Context

The code was written under the working name AgentPlane; the product is Tarmind. REL1
requires the rename before the first tag, because an installed command, a bundle id
and names stored on people's machines are expensive to change later. ADR-0032 allows
it only through REL1 and an ADR. On 2026-12-28 nobody outside the project used the
product, so old names need no support.

The owner first ticked other answers on #500: keep reading and cleaning up the old
refs (D1), and tell the user at first start where the old data is (D3). REL1 had also
planned to set the old attempt variable for one more release. On 2026-12-29 the owner
accepted this decision's departures from all three, and chose to remove the desktop's
Codex variable outright (D4, #544 option B).

## Decision

1. **Command and module.** The binary is `tarmind`, built from `cmd/tarmind`. The Go
   module is `github.com/Neuvelia/tarmind`, so that `go install` can work once the
   repository has that name.
2. **Environment.** Every `AGENTPLANE_*` variable becomes `TARMIND_*`. The engine
   sets and reserves only `TARMIND_ATTEMPT`; the old name gets no alias.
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
7. **`AGENTPLANE_CODEX_BIN` is removed, not renamed** (#544). The desktop app reads it
   under no name. The program of an agent comes only from Settings, Agents, and the
   `env_fallback` source is gone. No release ever had the variable.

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

Nothing below is announced by the CLI or the app.

- **An old run store seems to be gone.** `tarmind runs list` reads `.tarmind/runs` and
  lists nothing from `.agentplane/runs`. The files stay, and
  `--store-dir .agentplane/runs` still lists them. `.agentplane/` stays in this
  repository's `.gitignore`, because the logs in it must not be committed.
- **An old run with an accepted `isolation: worktree` unit cannot be opened.** Its log
  names `refs/agentplane/...`, which the event validator refuses. `runs list` and the
  desktop's list still show its stored status while its `summary.json` is current;
  without one they show it as `corrupt`, with no start time or graph. `runs show`,
  `runs export` and `runs resume` fail with `corrupt event log ... workspace refs must
  be under refs/tarmind`, and `GET /runs/{id}` answers `unknown run`. Nothing is
  damaged: the last build under the old name still reads it. Other old runs open as before.
- **Old refs and worktrees stay until someone deletes them.** The engine does not
  list, reuse or clean up `refs/agentplane/...`, `agentplane-...` worktrees or the old
  cache directory.
- **A script that reads `$AGENTPLANE_ATTEMPT` gets an empty value and no error.** A
  script that fails on purpose on attempt 1 then passes at once, so a loop can look
  green without having retried. The old name is also no longer reserved.
- **`AGENTPLANE_BIN`, `AGENTPLANE_STORE_DIR` and `AGENTPLANE_CODEX_BIN` are ignored
  without a message.** A development app then runs the default engine and store, and
  Codex is not connected until its program is chosen in Settings.
- **Desktop settings start empty.** That includes `recording.json`, which holds the
  list of variables to hide. The recording switches are in the same file and start off,
  so nothing is recorded at first. Someone who turns recording on again without setting
  the list again records values that the old list hid. Provider keys of connected agents
  are hidden independently of this list.
- Branches opened before the rename conflict with it.

## Compatibility and migration

Graph files do not change, except that a Shell script reading `$AGENTPLANE_ATTEMPT`
must read `$TARMIND_ATTEMPT`. The API routes and all schema versions are unchanged.

## Validation

The full checks and the desktop end-to-end test pass under the new name, and the
guard test finds no old name outside the listed records.
