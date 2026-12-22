# ADR-0082 - Workspace isolation (Git worktrees) on Windows

**Status:** proposed. Owner decision D2 = B of [#324](https://github.com/Neuvelia/agent-plane/issues/324) is ticked
("make worktree isolation work on Windows, a scope change of F3.1, recorded in an ADR"). Everything below that goes
beyond that decision is a proposal for the owner to accept, change or reject.
**Date:** 2026-12-22
**Amends:** [ADR-0024](0024-workspace-isolation-with-git-worktrees.md): the platform scope ("Linux and macOS only")
and, on Windows, decision 8 (default root leaf and directory names). The guarantees of ADR-0024 are unchanged.
**Related:** ADR-0060 decision 9 (Agent adapters fail closed on Windows), F3.4a (Job Objects, merged), #393 (Git
runner on Windows, F1.8, open), F3.1b, F3.1c (ADR-0041)
**Feature:** F3.1

## Context

ADR-0024 and the F3.1 spec support Linux and macOS only. On Windows, `internal/worktree` (25 tests) and the
`TestIsolation*` tests of `internal/runtime` (14) fail: they hard-code `/usr/bin/git`, use POSIX bounded-path checks
and assume POSIX permissions (Go reports mode 0777 for every writable directory, so `ensureRoot` refuses every
Windows root with "permissions 777"). There is no platform check and no "platform message"; Windows simply fails
there.

Open PR #393 fixes the Git runner's null device and Git path resolution on Windows (F1.8). F3.4a (Job Objects) is
merged, so a process tree can be owned on Windows. Agent adapters still fail closed on Windows
(`unsupported_platform`, ADR-0060 decision 9). F3.1 isolates only loop-enabled Agent units; Shell loop producers are
F3.1c (ADR-0041, proposed). So today isolation on Windows matters for running `internal/worktree` and the runtime
isolation tests natively (#324 D4 = A), for F3.1c Shell loop producers once they land, and for Agent adapters once
ADR-0060 decision 9 is lifted on Windows. The owner chose D2 = B in #324: support worktree isolation on Windows
rather than keep it Linux/macOS only.

## Decision

Proposed. ADR-0024's guarantees must hold on Windows without weakening: worktree under a runtime-owned root, refs as
the only delivery, no hooks, filter drivers refused, source checkout untouched (no write to any Git config, shared
by linked worktrees), a worktree is not a sandbox.

### 1. Git and linked worktrees

Windows uses the same mechanism: `git worktree add --detach` from the base SHA, `merge-tree --write-tree`,
`worktree remove`. Git is resolved the way #393 resolves it (no `/usr/bin/git`); the minimum remains 2.38. Hooks stay
disabled: `core.hooksPath` and `XDG_CONFIG_HOME` point at #393's no-git-dir path (on Windows the absolute Git
executable, a regular file; `NUL` is not used because as a path component it is relative to the working directory, so
a workspace could plant `NUL\pre-commit`), `GIT_CONFIG_GLOBAL` is `os.DevNull`, `core.fsmonitor=false`, and the
system config is not read. Delivery is unchanged: refs under `refs/agentplane/<run_id>/`.

Known gap, not changed here: Git LFS. The installer registers `filter.lfs.*` in the Windows system config, invisible
under the controlled environment, so `rejectFilterDrivers` (repository config only) accepts an LFS repository and the
worktree gets pointer files. Linux has the same gap through `git lfs install`. Refusing when `git check-attr filter`
names a filter for tracked paths is separate work.

### 1a. Line endings and system configuration

Git for Windows puts `core.autocrlf=true` (and `core.symlinks=false`, `filter.lfs.*`) in its system config. Under the
controlled environment that is dropped, with two effects: a CRLF text file whose mtime changed is reported modified
(a spurious `dirty_tracked` in preflight, and `source_workspace_changed` or a baseline difference in F1.8), and the
worktree is checked out with LF while Windows tools write CRLF, so the host snapshot would commit whole-file CRLF
rewrites onto `refs/agentplane/...`.

Proposed rule: preflight reads the effective `core.autocrlf` and `core.eol` once, with a separate read-only
`git config` that includes the system and global scopes, and the runner passes them with `-c` on every Git
invocation for that source (status, `worktree add`, snapshot, guard). Source and worktree then see the same
conversion. Any other system or global key stays ignored. When the user's `core.autocrlf` is `true` or `input`, with `core.autocrlf` `true` or `input`, a CRLF write in the worktree produces an LF blob.

### 2. Path canonicalisation and reparse points

Every path check (root outside source, bounded paths, confinement) compares canonical paths. On Windows the
canonical form comes from `GetFinalPathNameByHandle(FILE_NAME_NORMALIZED | VOLUME_NAME_DOS)`: the deepest existing
ancestor is opened with `FILE_FLAG_BACKUP_SEMANTICS` and the remainder is appended, as `resolveLoose` does today.
The `\\?\` prefix is stripped and `\\?\UNC\` becomes `\\`. This covers drive-letter case, directory case, 8.3 short
names and junctions. `filepath.EvalSymlinks` stays the implementation on Linux and macOS; on Windows it is not
enough, because since Go 1.23 it does not evaluate mount points and fails on a path through a junction.

- Comparison is case-insensitive on Windows volumes (the per-directory case-sensitivity flag is honoured when set).
- UNC and `\\?\` paths are accepted only if they canonicalise to a local volume (see the volume rule in section 5).
- A worktree root and a source on different drives are allowed.
- Every confinement or walk check treats reparse points like symlinks: `os.Lstat` reports a junction as
  `ModeIrregular`, not `ModeSymlink`. A junction can be created without privilege (`mklink /J`), so an agent or a
  Shell can create one inside a worktree. The same rule covers the final-path symlink case.
- NTFS-protected names in tracked paths (`aux.c`, `con/`, trailing dot or space, `.git~1`) are refused, see section 5.

### 3. Long paths and the root

Git and Go's `os` handle long paths, but the child tools (Shell, Gate, agents) may not and the runtime cannot detect
that, so the budget is always `MAX_PATH` (259 usable characters), never "whatever this process can use". On Windows
the runner passes `-c core.longpaths=true` on every Git invocation (without it `git worktree add` fails with
`Filename too long`); nothing is written to any config.

The default root stays `os.UserCacheDir()/agentplane/...`, which is `%LOCALAPPDATA%` on Windows (non-roaming,
per-user, not under OneDrive), with the leaf shortened to `wt`: `%LOCALAPPDATA%\agentplane\wt`. Directory names
become `agentplane-<first 16 hex of sha256(runID + "/" + nodeRunID)>` (the `agentplane-` prefix stays, so crash
leftovers remain identifiable; a collision is still refused by `requireAbsent`; the full path stays in events). This
applies on Windows only. Budget with a user name of length `u`: the ADR-0024 default
(`...\AppData\Local\agentplane\worktrees\agentplane-<uuid>-<uuid>\`) takes 130 + `u` characters and leaves about
129 - `u` for repository paths; the proposed root takes about 66 + `u` and leaves about 193 - `u`. Preflight refuses
a base tree whose longest tracked path does not fit (`path_too_long`).

### 4. Permissions, locking and removal

- ACL: the current user's SID (who must also be the owner), SYSTEM and `BUILTIN\Administrators` are the allowed
  ACEs; a stock profile grants exactly those, but installed software can add entries (an app-sandbox SID, a sandbox users group). Any other ACE that grants read or write
  (Everyone, Users, Authenticated Users, another user's SID) makes preflight refuse an existing root (`worktree_root`) with an actionable message naming the ACE. The default root therefore does not depend on inheritance: the runtime creates it with a protected DACL. A
  root the runtime creates gets a protected DACL with exactly those three. On Windows this replaces the POSIX mode
  check in `ensureRoot`. This is verification of the root, not a sandbox.
- Removal: one `git worktree remove --force`. After a failure Git has already deleted most files and unregistered the
  worktree, so retrying Git fails with exit 128. Instead: bounded retries, with a fixed back-off, of a confined
  filesystem removal of exactly the created path (clearing read-only attributes of files left in the worktree; a
  linked worktree holds only a `.git` file, the objects live in the source repository), then `git worktree prune`.
  After the retries report `cleanup_failed` with the path, as in ADR-0024 decision 8; a cleanup failure never
  changes run status.
- A process that still holds a handle inside the worktree is stopped through the F3.4a Job Object before removal.
  Removal never runs while the job is alive.

### 5. Preflight errors

Names are platform-neutral and reuse the taxonomy of `internal/worktree/errors.go` (root problems are
`worktree_root`, source problems are `workspace`):

| Code | When |
| --- | --- |
| `worktree_root` (existing) | the root ACL is broader than allowed; the root is on a network drive (`GetDriveType`) or on a volume that is not NTFS or ReFS (`GetVolumeInformation`) |
| `workspace` (existing) | the same volume rule for the source checkout |
| `symlinks_unsupported` (new) | the base tree has `120000` entries and the effective `core.symlinks` under the controlled environment is not `true` (init and clone write `false` when links cannot be created), or a link-creation probe in the root fails; `core.symlinks=true` is never forced, because without the refusal Git silently checks symlinks out as plain files |
| `path_too_long` (new) | the longest tracked path in the base tree does not fit under the root within `MAX_PATH` |
| `case_collision` (new) | the base tree has paths that differ only by case and the volume is case-insensitive (`core.ignorecase`) |
| `unrepresentable_path` (new) | a tracked path is NTFS-protected (`aux.c`, `con/`, trailing dot or space, `.git~1`); otherwise `core.protectNTFS` refuses the checkout and it would surface as `worktree_create` |

`case_collision` applies on any case-insensitive volume, so it also changes macOS behaviour: APFS is
case-insensitive by default, the checkout overwrites one path, status shows a spurious modification and the snapshot
would commit it. Existing codes (`filter_driver`, `submodule`, `dirty_tracked`, `git_version`) apply unchanged.
Symlink-heavy repositories stay unsupported unless links can be created (Developer Mode or an elevated process).

### 6. Interaction with other features

- #393 (Git runner) and F3.4a (process ownership) are prerequisites; the tasks below start after #393 merges.
- F3.1b (upstream visibility) and F3.1c (Shell isolation, ADR-0041) are Linux/macOS today and inherit this ADR's
  platform rules when they land.
- ADR-0060 decision 9 stays: Agent adapters keep failing closed on Windows. This ADR does not enable them.
- F3.1b-AC13, `F3.1b-downstream-file-visibility.md`, `F3.1c-shell-workspace-isolation.md` and ADR-0041 say Windows
  "fails preflight with the existing platform message". No such message exists. Once accepted, this ADR supersedes
  those Windows lines; they are amended in the first W-task pull request, not in the one that adds this ADR.

## Alternatives considered

### A. Linux/macOS only (D2 = A)

Pros: no work, no new failure modes.
Cons: `internal/worktree` and the isolation tests cannot run natively on Windows, and F3.1c Shell loop producers and
future Windows agents cannot use isolation. Rejected by the owner (D2 = B).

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

- A set of Windows-specific preflight checks and removal logic, and a few new codes.
- Reading `core.autocrlf` and `core.eol` once and passing them on every call is a small, deliberate exception to "no
  system or global config", with one more preflight Git call.
- Symlink-heavy repositories need Developer Mode or elevation.
- Real filesystems (antivirus, indexers) make cleanup flaky; mitigated by bounded retries and reporting, never by
  ignoring.

## Compatibility and migration

Additive. No graph, event schema (stays at 20) or storage change: the new codes appear only in preflight errors.
Linux behaviour is unchanged. macOS behaviour changes in one case: `case_collision` now refuses a base tree with
case-only path differences on a case-insensitive volume. The F3.1 spec "Windows" non-goal is replaced by the section
that points here, once this ADR is accepted.

## Validation

- `internal/worktree` and `internal/runtime` `TestIsolation*` pass natively on Windows, with no skip added for
  Windows; tests build paths from `t.TempDir()` and `filepath.Join`.
- Table tests for canonicalisation: drive-letter case, 8.3 names, junctions, UNC and `\\?\` forms, reserved names.
- Confinement tests with a junction created by `mklink /J` pointing out of the worktree (escape refused).
- A CRLF checkout with a touched file is not reported dirty; a CRLF write in the worktree produces an LF blob.
- A removal test holds an open file with share mode none and asserts one Git call, the bounded retries (back-off
  injected, no sleeps), `git worktree prune`, `cleanup_failed` and the reported path.
- ACL tests build the ACL explicitly (they do not rely on inheritance): owner, SYSTEM and Administrators accepted; an extra Users, Everyone or sandbox-group ACE refused with an actionable message; a runtime-created root has a protected DACL with exactly those three.
- After W-T1..W-T5 and the other #324 groups (#393, #394, #395) are green, `check (windows-x64)` moves from the
  manual `ci-other-os.yml` into `ci.yml` as a required check (#324 D4 = A).
- The real-agent demo stays Linux/macOS until an adapter leaves `unsupported_platform`.
