# ADR-0082 - Workspace isolation (Git worktrees) on Windows

**Status:** accepted in full (owner, 2026-12-22, F3.1-Q10); implementation in progress (tasks W-T1..W-T6 in the F3.1 spec; W-T4 is done since #701, where isolated Shell units run on Windows; open: W-T6). It
details owner decision D2 = B of [#324](https://github.com/Neuvelia/agent-plane/issues/324) ("make worktree isolation
work on Windows, a scope change of F3.1, recorded in an ADR"). Accepted with F3.1-Q10: the short default root with
hashed directory names (section 3), the Windows-only line-endings rule (1a), no new event schema number (2a), the four
new preflight codes including `case_collision` on macOS (5), and the W-T1..W-T6 split. Amended on 2027-01-01 (section 5, `case_collision`).
**Date:** 2026-12-22
**Amends:** [ADR-0024](0024-workspace-isolation-with-git-worktrees.md): the platform scope ("Linux and macOS only");
on Windows, decision 7 (the effective `core.autocrlf` and `core.eol` are read from system and global config and passed
with `-c`; the hooks path is not `/dev/null`) and decision 8 (default root leaf, directory names, ACL instead of mode
`0700`, removal); on macOS, preflight (`case_collision`, section 5). The guarantees of ADR-0024 are unchanged.
**Related:** ADR-0060 decision 9 (Agent adapters fail closed on Windows), F3.4a (Job Objects, merged), #393 (Git
runner on Windows, F1.8, merged), F3.1b, F3.1c (ADR-0041)
**Feature:** F3.1

## Context

ADR-0024 and the F3.1 spec support Linux and macOS only. On Windows, `internal/worktree` (25 tests) and the
`TestIsolation*` tests of `internal/runtime` (14) fail: they hard-code `/usr/bin/git`, use POSIX bounded-path checks
and assume POSIX permissions (Go reports mode 0777 for every writable directory, so `ensureRoot` refuses every
Windows root with "permissions 777"). Agent isolation has no platform check and no
"platform message"; Windows simply fails there. Shell isolation (F3.1c, #403) refuses other platforms with
`requireShellPlatform` (`internal/worktree/directory.go`).

#393 (merged) fixes the Git runner's null device and no-config paths on Windows (F1.8); in `internal/gitlocate` it
changes only tests, Git path resolution itself is unchanged. F3.4a (Job Objects) is
merged, so a process tree can be owned on Windows. Agent adapters still fail closed on Windows
(`unsupported_platform`, ADR-0060 decision 9). F3.1 isolates loop-enabled Agent units and, since
F3.1c (ADR-0041, accepted), Shell loop producers. So today isolation on Windows matters for running `internal/worktree` and the runtime
isolation tests natively (#324 D4 = A), for F3.1c Shell loop producers, and for Agent adapters once
ADR-0060 decision 9 is lifted on Windows. The owner chose D2 = B in #324: support worktree isolation on Windows
rather than keep it Linux/macOS only.

## Decision

ADR-0024's guarantees must hold on Windows without weakening: worktree under a runtime-owned root, refs as
the only delivery, no hooks, filter drivers refused, source checkout untouched (no write to any Git config, shared
by linked worktrees), a worktree is not a sandbox.

### 1. Git and linked worktrees

Windows uses the same mechanism: `git worktree add --detach` from the base SHA, `merge-tree --write-tree`,
`worktree remove`. Git is resolved by the existing `internal/gitlocate` (from PATH); the minimum remains 2.38. Hooks stay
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

Rule, on Windows only (Linux and macOS keep ignoring system and global config): preflight reads the effective
`core.autocrlf` and `core.eol` once, with a separate read-only `git config` that includes the system and global
scopes, and the runner passes them with `-c` on every Git invocation for that source (status, `worktree add`,
snapshot, guard). Source and worktree then see the same conversion. Any other system or global key stays ignored. When
the effective `core.autocrlf` is `true` or `input`, a CRLF write in the worktree produces an LF blob, except for a
file already committed with CRLF: Git does not normalise it and its blob keeps CRLF.

### 2. Path canonicalisation and reparse points

Every path check (root outside source, bounded paths, confinement) compares canonical paths. On Windows the
canonical form comes from `GetFinalPathNameByHandle(FILE_NAME_NORMALIZED | VOLUME_NAME_DOS)`: the deepest existing
ancestor is opened with `FILE_FLAG_BACKUP_SEMANTICS` and the remainder is appended, as `resolveLoose` does today.
The `\\?\` prefix is stripped and `\\?\UNC\` becomes `\\`. This covers drive-letter case, directory case, 8.3 short
names and junctions. `filepath.EvalSymlinks` stays the implementation on Linux and macOS; on Windows it is not
enough, because since Go 1.23 it does not evaluate mount points and fails on a path through a junction.

- Comparison is case-insensitive on Windows volumes (the per-directory case-sensitivity flag is honoured when set).
  Implemented without case folding: Windows returns the case stored on disk, so canonical paths compare exactly.
- UNC and `\\?\` paths are accepted only if they canonicalise to a local volume (see the volume rule in section 5).
- A worktree root and a source on different drives are allowed.
- Every confinement or walk check treats reparse points like symlinks: `os.Lstat` reports a junction as
  `ModeIrregular`, not `ModeSymlink`. A junction can be created without privilege (`mklink /J`), so an agent or a
  Shell can create one inside a worktree. The same rule covers the final-path symlink case.
- Tracked paths that Windows or NTFS cannot represent safely are refused, see `unrepresentable_path` in section 5.

### 2a. Absolute paths in events

Today every isolated node would fail on Windows even with a working worktree. `validLocalDirectory`
(`internal/domain/events/workspace.go`) requires a leading `/` for `workspace_prepared.path` and `source_root`,
`workspace_released.path` (the policy `scope_root` accepts a drive path since
[ADR-0085](0085-windows-scope-root-in-policy-events.md)); `prepareIsolated` (`internal/runtime/isolation.go`) validates
the payload and fails the node with `E_WORKSPACE_CREATE`. `validateIntegrateInput` (`internal/worktree/integrate.go`)
has the same check on `src.Root`.

The accepted form widens to: a POSIX absolute path (as today), or a canonical Windows drive path, `X:\...` with a drive
letter. Drive-relative (`X:foo`), rooted without a drive (`\foo`), UNC and `\\?\` forms stay refused; section 2
canonicalises to a drive path first. The length, UTF-8 and control-character bounds are unchanged. The event check is
lexical and the same on every OS, so a log written on Windows can be read on Linux. `src.Root` is checked with
`filepath.IsAbs`, as `validateCreate` already does.

No event type or field changes, but the accepted values of a durable contract do. The event schema number does not
change (owner, F3.1-Q10; the same as ADR-0085 for `scope_root`). The decoder validates payloads, so an older binary
refuses such a record either way:

- **Keep the current number (chosen).** Validation only accepts more than before, as in ADR-0074. An older binary
  reports a log holding a Windows path as corrupt; logs without one stay readable by it.
- **Take the next number (rejected).** An older binary reports "unsupported schema" instead of "corrupt", but for every log the
  new version writes, on every OS.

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
129 - `u` for repository paths; the new root takes about 66 + `u` and leaves about 193 - `u`. Preflight refuses
a base tree whose longest tracked path does not fit (`path_too_long`).

### 4. Permissions, locking and removal

- ACL: only the current user's SID, SYSTEM and `BUILTIN\Administrators` may have ACEs on the root, and the current
  user's SID must be its owner. A stock profile grants exactly those three, but installed software can add entries (an
  app-sandbox SID, a sandbox users group), so the runtime does not depend on inheritance: it creates the root with a
  protected DACL holding exactly those three ACEs. It also sets the owner to the user's SID explicitly in the same
  security descriptor, because objects created by an elevated administrator can otherwise be owned by
  `BUILTIN\Administrators` and the next run would refuse its own root.
- An existing root with another owner, or with any other ACE that grants read or write (Everyone, Users, Authenticated
  Users, another user's SID), is refused (`worktree_root`) with an actionable message naming the owner or the ACE. On
  Windows this replaces the POSIX mode check in `ensureRoot`. It verifies the root; it is not a sandbox.
- Removal: one `git worktree remove --force <path>`. When it fails on a locked file, Git has usually deleted most files
  and already unregistered the worktree, so repeating it exits 128. Instead: bounded retries, with a fixed back-off, of
  a confined filesystem removal of exactly the created path (clearing read-only attributes of files left in the
  worktree; a linked worktree holds only a `.git` file, the objects live in the source repository). Once the directory
  is gone, and only if `git worktree list --porcelain` still lists that path, a targeted
  `git worktree remove --force <path>` drops its registration (it exits 0 for a registered worktree whose directory is
  missing).
- (Decided by the owner on 2027-01-01, #702, not implemented: for a worktree adopted from an earlier process the order is
  reversed, first the confined removal and then the targeted Git removal; ADR-0095, "Amendment 2026-12-31", B3. A live
  run's own removal follows later, as a change to this section after #699.)
- `git worktree prune` is never used: it is repository-wide and would deregister the user's own worktrees whose
  directories are temporarily absent (an unplugged drive), while ADR-0024 decision 8 lets the runtime remove only what
  it created in this run.
- If the directory or the registration remains after the retries, report `cleanup_failed` with the path, as in ADR-0024
  decision 8; a cleanup failure never changes run status.
- A process that still holds a handle inside the worktree is stopped through the F3.4a Job Object before removal.
  Removal never runs while the job is alive: if the job cannot be emptied within its bound, removal is skipped, the
  worktree is retained and `cleanup_failed` is reported with the path.

Implementation note (#699): the jobs that are ended are those of the process trees the run started with the worktree,
or a directory in it, as working directory. `internal/worktree` reaches them through its `Processes` port, which
`cmd/tarmind` implements. It takes effect with W-T4, which lets a run create worktrees on Windows. Accepted (owner, 2027-01-01, #699 D1 = A).

### 5. Preflight errors

Names are platform-neutral and reuse the taxonomy of `internal/worktree/errors.go` (root problems are
`worktree_root`, source problems are `workspace`):

| Code | When |
| --- | --- |
| `worktree_root` (existing) | the root ACL is broader than allowed or its owner is not the current user; the root is on a network drive (`GetDriveType`) or on a volume that is not NTFS or ReFS (`GetVolumeInformation`) |
| `workspace` (existing) | the same volume rule for the source checkout |
| `symlinks_unsupported` (new) | the base tree has `120000` entries and the effective `core.symlinks` under the controlled environment is not `true` (init and clone write `false` when links cannot be created), or a link-creation probe in the root fails; `core.symlinks=true` is never forced, because without the refusal Git silently checks symlinks out as plain files |
| `path_too_long` (new) | the longest tracked path in the base tree does not fit under the root within `MAX_PATH` |
| `case_collision` (new) | the base tree has paths that differ only by case and the volume of the **worktree root** is case-insensitive; the source's `core.ignorecase` is not used, because the source can be on another volume and the key can be stale |
| `unrepresentable_path` (new) | a tracked path has a component that is a reserved device name (`aux.c`, `con/`), ends with a dot or space, contains a character Windows does not allow (`:` `?` `*` `<` `>` `\|` `"` `\` or a control character), or is an NTFS alias of `.git` (`git~1`, `.git::$INDEX_ALLOCATION`); without this check the checkout fails and surfaces as `worktree_create` |

`symlinks_unsupported`, `path_too_long` and `unrepresentable_path` apply on Windows only; `case_collision` applies on
Windows and macOS.

Order. `worktree.Preflight` documents that it changes nothing on disk and runs before `NewManager` creates the root
(`cmd/agentplane/workspaces.go`), so a rejected run leaves nothing behind. That stays true:

1. `Preflight`, read-only: Git version; root path, volume and, if the root exists, its owner and ACL; submodules; HEAD
   resolved to the base SHA; then the base-tree checks (`unrepresentable_path`, `case_collision`, `path_too_long`, the
   `core.symlinks` part of `symlinks_unsupported`); then `dirty_tracked` and `filter_driver`. The tree checks come
   before `rejectDirtyTracked` because a colliding or unrepresentable path makes the source itself look modified, and
   "commit or stash" would be the wrong advice. Volume and case-sensitivity are queried without writing, on the root or,
   when it does not exist yet, on its deepest existing ancestor.
2. `NewManager` creates or verifies the root.
3. The link-creation probe, the only one that writes, runs last and only when the base tree has `120000` entries: one
   link under a unique name in the root, always removed. If it fails, directories this run created for the root are
   removed when empty; a root that already existed is left as it was.

`case_collision` changes macOS behaviour: APFS is case-insensitive by default, the checkout overwrites one path,
status shows a spurious modification and the snapshot would commit it. Existing codes (`filter_driver`, `submodule`,
`dirty_tracked`, `git_version`) apply unchanged. Symlink-heavy repositories stay unsupported unless links can be
created (Developer Mode or an elevated process).

*Amendment 2027-01-01 (owner decision #697 D1 = A):* `case_collision` is implemented as above, with two accepted
differences. Every Windows volume counts as case-insensitive: the flag that makes one directory case-sensitive is not
read. A macOS volume that gives no answer about case is refused with `worktree_root`.

### 6. Interaction with other features

- #393 (Git runner) and F3.4a (process ownership) are prerequisites; both are merged.
- F3.1b (upstream visibility, not implemented) and F3.1c (Shell isolation, ADR-0041) are Linux/macOS today and
  inherit this ADR's platform rules; W-T4 lifts the F3.1c refusal `requireShellPlatform` on Windows.
- ADR-0060 decision 9 stays: Agent adapters keep failing closed on Windows. This ADR does not enable them.
- F3.1b-AC13, `F3.1b-downstream-file-visibility.md`, `F3.1c-shell-workspace-isolation.md` and ADR-0041 say Windows
  "fails preflight with the existing platform message". No such message existed; F3.1c added its own refusal. This ADR supersedes
  those Windows lines; they were amended with W-T1.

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

- One isolation model on all three platforms; ADR-0024's guarantees, event types and event fields are unchanged.
- `internal/worktree` and the isolation tests run natively on Windows in CI.

### Negative / trade-offs

- A set of Windows-specific preflight checks and removal logic, and a few new codes.
- Reading `core.autocrlf` and `core.eol` once and passing them on every call is a small, deliberate exception to "no
  system or global config", with one more preflight Git call.
- Symlink-heavy repositories need Developer Mode or elevation.
- Real filesystems (antivirus, indexers) make cleanup flaky; mitigated by bounded retries and reporting, never by
  ignoring.
- Event path fields accept a second absolute form, so consumers must not assume a leading `/`.

## Compatibility and migration

No graph or storage change, and no new event type or field; the new codes appear only in preflight errors. The accepted
form of absolute paths in events widens (section 2a); existing logs stay valid. The event schema number does
not change. Linux behaviour is unchanged. macOS behaviour changes in one case:
`case_collision` now refuses a base tree with case-only path differences when the worktree root is on a
case-insensitive volume. The F3.1 spec already limits its "Windows" non-goal to tasks 1-5 and points to its "Windows"
section; Windows stays unsupported until the W-tasks land.

## Validation

- `internal/worktree` and `internal/runtime` `TestIsolation*` pass natively on Windows, with no skip added for
  Windows; tests build paths from `t.TempDir()` and `filepath.Join`.
- Table tests for canonicalisation: drive-letter case, 8.3 names, junctions, UNC and `\\?\` forms.
- Table tests for `unrepresentable_path`: reserved names, trailing dot or space, each disallowed character, `git~1`.
- Event tests on every OS: a `X:\...` path is accepted and round-trips in `workspace_prepared`, `workspace_released` and
  `policy_evaluated`; relative, drive-relative, UNC and `\\?\` forms are refused. `Integrate` accepts a Windows
  `src.Root`.
- `case_collision` follows the root's volume when source and root differ in case-sensitivity, and is reported instead of
  `dirty_tracked` for a colliding source checkout.
- A preflight rejection leaves no root and no probe file, including after a failed link-creation probe.
- Confinement tests with a junction created by `mklink /J` pointing out of the worktree (escape refused).
- With `core.autocrlf` `true` or `input`: a CRLF write to a file not already committed with CRLF produces an LF blob;
  with `true`, a CRLF checkout with a touched file is not reported dirty. A file already committed with CRLF keeps it.
- A removal test holds an open file with share mode none and asserts one Git removal call before the bounded retries
  (back-off injected, no sleeps), then `cleanup_failed` and the reported path. A second releases the file and asserts
  that directory and registration are gone, with the targeted `git worktree remove --force` run only if still listed.
- An unrelated worktree of the same repository whose directory is absent stays registered after removal.
- A job that cannot be emptied yields `cleanup_failed` with the path and no removal call.
- ACL tests build the ACL explicitly (they do not rely on inheritance): owner, SYSTEM and Administrators accepted; an
  extra Users, Everyone or sandbox-group ACE, or another owner, refused with an actionable message; a runtime-created
  root has a protected DACL with exactly those three and the user's SID as owner, also from an elevated process.
- After W-T1..W-T5 and the other #324 groups (#393, #394, #395) are green, `check (windows-x64)` moves from the
  manual `ci-other-os.yml` into `ci.yml` as a required check (#324 D4 = A).
- The real-agent demo stays Linux/macOS until an adapter leaves `unsupported_platform`.
