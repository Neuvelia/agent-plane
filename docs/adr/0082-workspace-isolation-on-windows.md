# ADR-0082 - Workspace isolation (Git worktrees) on Windows

**Status:** proposed. Owner decision D2 = B of [#324](https://github.com/Neuvelia/agent-plane/issues/324) is ticked
("make worktree isolation work on Windows, a scope change of F3.1, recorded in an ADR"). Everything below that goes
beyond that decision is a proposal for the owner to accept, change or reject.
**Date:** 2026-12-22
**Amends:** [ADR-0024](0024-workspace-isolation-with-git-worktrees.md) platform scope ("Linux and macOS only"); the
guarantees of ADR-0024 are unchanged.
**Related:** ADR-0060 decision 9 (Agent adapters fail closed on Windows), F3.4a (Job Objects, merged), #393 (Git
runner on Windows, F1.8, open), F3.1b, F3.1c (ADR-0041)
**Feature:** F3.1

## Context

ADR-0024 and the F3.1 spec support Linux and macOS only. On Windows, `internal/worktree` (25 tests) and the
`TestIsolation*` tests of `internal/runtime` (14) fail: they hard-code `/usr/bin/git`, use POSIX bounded-path checks
and assume POSIX permissions. Open PR #393 fixes the Git runner's `/dev/null` and Git path resolution on Windows
(F1.8). F3.4a (Job Objects) is merged, so a process tree can be owned on Windows. Agent adapters still fail closed
on Windows (`unsupported_platform`, ADR-0060 decision 9), so today isolation matters on Windows for Shell and Gate
tests and for the agents that will follow. The owner chose D2 = B in #324: support worktree isolation on Windows
rather than keep it Linux/macOS only.

## Decision

Proposed. ADR-0024's guarantees must hold on Windows without weakening: worktree under a runtime-owned root, refs as
the only delivery, no hooks, filter drivers refused, source checkout untouched, a worktree is not a sandbox.

### 1. Git and linked worktrees

Windows uses the same mechanism: `git worktree add --detach` from the base SHA, `merge-tree --write-tree`,
`worktree remove`. Git is resolved the way #393 resolves it (no `/usr/bin/git`); the minimum remains 2.38. Hooks stay
disabled with the platform's null device (`NUL`, set by #393's runner), `core.fsmonitor=false`, no system or global
config. Delivery is unchanged: refs under `refs/agentplane/<run_id>/`.

### 2. Path canonicalisation

Every path check (root outside source, bounded paths, confinement) compares canonical paths:

- volume-qualified, resolved with the final path from the filesystem (`GetFinalPathNameByHandle`, via
  `filepath.EvalSymlinks` plus a volume check), so `C:\a`, `c:\A`, 8.3 short names (`PROGRA~1`) and junctions of the
  same directory compare equal;
- comparison is case-insensitive on Windows volumes (the case-sensitivity flag of the directory is honoured when
  set);
- UNC paths and `\\?\` extended paths are accepted only if they canonicalise to a local fixed volume; network and
  removable volumes are refused;
- a worktree root and a source on different drives are allowed (no relative path between them is needed);
- reserved device names (`CON`, `NUL`, `AUX`, ...), trailing dots or spaces and alternate data streams in a ref-safe
  or directory name are refused. Directory names already derive from run and node-run IDs, so this only guards the
  root and the source.

### 3. Long paths

Preflight sets `core.longpaths=true` for runtime-created checkouts and refuses a root whose depth makes the longest
expected path exceed the limit the process can use (`MAX_PATH` unless the long-path manifest or registry setting is
active). The default root is kept short (`%LOCALAPPDATA%\agentplane\wt`, run and node IDs abbreviated by a stable hash
suffix) so the common case needs no registry change.

### 4. Locking, removal and permissions

- Removal retries with a bounded number of attempts and a fixed back-off on sharing violations (antivirus, indexers),
  and clears the read-only attribute on Git object files. After the retries it reports `cleanup_failed` with the
  path, exactly as ADR-0024 decision 8; a cleanup failure never changes run status.
- A process that still holds a handle inside the worktree (an agent child) is stopped through the F3.4a Job Object
  before removal. Removal never runs while the job is alive.
- The `0700` root becomes a protected ACL: the current user (and SYSTEM) only, inheritance removed; preflight reads
  the ACL back and refuses a root that grants access to a broader principal. This is verification, not enforcement of
  a sandbox.

### 5. Unsupported, each a preflight error with a code

New `worktree.Code` values (proposed names):

| Code | When |
| --- | --- |
| `windows_symlink` | the repository has tracked symlinks (`mode 120000`) and the process cannot create symlinks (no Developer Mode or privilege) |
| `windows_path` | the source or root is on a network or removable volume, or has an unrepresentable path |
| `windows_long_path` | the longest tracked path in the base tree cannot fit under the chosen root |
| `windows_root_acl` | the worktree root ACL is broader than the current user |
| `windows_case_collision` | the base tree has paths that differ only by case on a case-insensitive volume |

Existing codes (`filter_driver`, `submodule`, `dirty_tracked`, `git_version`) apply unchanged. Symlink-heavy
repositories without Developer Mode stay unsupported; Developer Mode or an elevated process makes them work.

### 6. Interaction with other features

- #393 (Git runner) and F3.4a (process ownership) are prerequisites; the tasks below start after #393 merges.
- F3.1b (upstream visibility) and F3.1c (Shell isolation, ADR-0041) are Linux/macOS today. They inherit this ADR's
  platform rules when they land; neither is changed by it.
- ADR-0060 decision 9 stays: Agent adapters keep failing closed on Windows. This ADR does not enable them.

## Alternatives considered

### A. Linux/macOS only (D2 = A)

Pros: no work, no new failure modes.
Cons: Shell/Gate isolation tests and the future Windows agents cannot use isolation. Rejected by the owner (D2 = B).

### B. WSL-only isolation

Pros: reuses the POSIX code unchanged.
Cons: requires WSL, a Linux Git and a path bridge (`\\wsl$`); breaks the F3.4a process ownership on the Windows
side and the single-binary local story. Native Git on the Windows checkout is the common case.

### C. Copy-based isolation

Pros: no Git worktree metadata, no locking in the source's `.git`.
Cons: slow on large repositories, loses the cheap base-SHA snapshot and the ref delivery of ADR-0024, a second
isolation mechanism to maintain on one platform.

## Consequences

### Positive

- One isolation model on all three platforms; ADR-0024's guarantees and events are unchanged.
- `internal/worktree` and the isolation tests run natively on Windows in CI.

### Negative / trade-offs

- A set of Windows-specific preflight errors and retry logic in removal.
- Symlink-heavy repositories need Developer Mode or elevation.
- Real filesystems (antivirus, indexers) make cleanup flaky; mitigated by bounded retries and reporting, never by
  ignoring.

## Compatibility and migration

Additive. No graph, event schema (stays at 20) or storage change: the new error codes appear only in preflight
errors. Linux and macOS behaviour is unchanged. The F3.1 spec "Windows" non-goal is replaced by the section that
points here, once this ADR is accepted.

## Validation

- `internal/worktree` and `internal/runtime` `TestIsolation*` pass natively on Windows, with no skip added for
  Windows; tests build paths from `t.TempDir()` and `filepath.Join`.
- New table tests for canonicalisation: drive-letter case, 8.3 names, junctions, UNC and `\\?\` forms, reserved
  names.
- A removal test holds an open handle and asserts the bounded retry, `cleanup_failed` and the reported path.
- The CI job `check (windows-x64)` (#324 D4 = A) runs these packages.
- The real-agent demo stays Linux/macOS until an adapter leaves `unsupported_platform`.
