# Git-observed workspace guidance

The root `AGENTS.md` applies here. This file adds rules for
`internal/gitstate/`, the provider-neutral Git snapshot helper used by the
Codex adapter and the opt-in changed-files scope Gate. It observes local
state; it does not run a graph, decide a Gate verdict or isolate a workspace.

## Find the owner

| Concern | Start here |
| --- | --- |
| Controlled Git invocation (shared with `internal/worktree`) | `run.go`: `Run`, `RunOptions`, `RunError` |
| Line-ending settings of the user, Windows only (ADR-0082 1a): the one read of system/global config, passed on through the context | `lineendings.go`: `EffectiveLineEndings`, `WithLineEndings` |
| Workspace root and HEAD checks | `snapshot.go`: `git`, `CanonicalWorkspace` |
| Index/working-file snapshots, ignored inventory and path confinement | `snapshot.go`: `snapshotAfter`, `ignoredInventory`, `ConfinedPath` |
| Runtime-owned scope baseline including ignored files | `snapshot.go`: `Capture`, `Changed` |
| Read-only working-tree counts (modified, untracked) for the validate preflight (ADR-0073) | `count.go`: `CountWorkingTree`, `CountError` |
| Git control locations (Git dirs, config-named hooks, exclude/attribute/include files and program paths) for the Git guard | `control.go`: `GitControlPaths` |
| Git control-file guard shared by every adapter whose agent can write files (ADR-0051 §4): fingerprints before and after a run | `guard.go`: `Guard`, `NewGuard`, `GuardError`; `guardprint.go`: what is hashed and skipped; `guardnested.go`: `.git` entries that appear anywhere below the workspace |
| Every file the compared commit does not hold as it is (also one whose text a conversion such as `ident` hides from Git's comparison; not a CRLF checkout), ignored ones apart, and what the files do not show (unlisted folders, moved HEAD, other staged content), for the search of a resume (ADR-0029 amendment 2026-12-31) | `uncommitted.go`: `Uncommitted`; `uncommitted_test.go` |
| Adapter metadata snapshot excluding ignored contents | `snapshot.go`: `SnapshotNow`, `SnapshotAfter`, `IgnoredInventory`, `ChangedSnapshots` |
| Scope baseline lifetime and Gate verdict | `internal/runtime/loop.go`, `internal/gate/changed_files.go` |
| What an abandoned node run left that still differs from its baseline commit (F3.3-Q14) | `leftovers.go`: `Leftovers`; `leftovertree.go`: what is read; `leftovercompare.go`: when a path differs; `retryleftovers.go`: `ObserveRetryLeftovers` over `domain/resume` entries |
| Codex adapter evidence and error translation | `internal/agent/codex/git.go` |

## Preserve these contracts

- `Leftovers` compares index and working tree with the recorded baseline
  commit, never with `HEAD`, and fails closed: a commit, path or repository it
  cannot read is an error, never "clean". The config and the recorded paths are
  untrusted: it runs no filter driver (also one with an empty name), fetches
  nothing (`GIT_ALLOW_PROTOCOL=none`, `GIT_NO_LAZY_FETCH=1`), ignores
  replacement refs, and lets `core.fileMode`/`core.symlinks` relax the mode
  bit and link type. Content is compared as Git would store it: attributes and
  line-ending settings of the repository can hide a byte difference.
- `ObserveRetryLeftovers` compares each path with one baseline. Nodes can share
  a workspace, so an entry's baseline can come from another node's check; the
  order of `resume.RetryLeftovers` matters, because a later widening entry
  skips what an earlier one covers. Which paths are accepted work is decided in
  `domain/resume`, not here.
- Require an absolute workspace that resolves to the exact root of an
  initialized, non-bare Git worktree with a committed HEAD. `git()` delegates
  to the exported `Run`, the only way this repository starts Git: it calls
  the `git` found on PATH (`gitlocate.ResolveGit`, `ErrGitNotFound` when absent; relative results refused, macOS shim guarded) with structured arguments, a controlled environment (`Environment`),
  disabled optional locks/fsmonitor and no configured hooks or global/system
  config. Git never contacts a remote (`GIT_ALLOW_PROTOCOL=none`,
  `GIT_NO_LAZY_FETCH=1`, in `Environment` so no caller can leave them out) and
  never treats a folder that only holds Git files as a repository
  (`safe.bareRepository=explicit`); see the ADR-0073 amendment and
  `offline_read_test.go`. `HOME` is the user's home so a `~/` path in the repository's local
  config expands (issue #253). The values that keep user config out do not
  rely on Git for Windows' emulation of `/dev/null`: `GIT_CONFIG_GLOBAL` is
  the platform null device (`os.DevNull`), and the directory-valued
  `XDG_CONFIG_HOME` and `core.hooksPath` are `noGitDir(gitPath)`: `/dev/null`
  on Unix, the absolute git executable (a regular file, so no config,
  ignore/attributes file or hook can exist under it) on Windows. `NUL` is not
  used there because as a path component it is a relative name that resolves
  inside the working directory (`NUL/git/ignore`, `NUL/pre-commit`), which a
  workspace could populate. This keeps the per-user default ignore/attributes
  files out, so evidence follows the repository's
  rules only. By default each Git subprocess has a five-second context bound and a
  16 MiB stdout bound (callers such as `internal/worktree` pass larger
  timeouts through `RunOptions`); `Run` exposes only `Write` to the process so
  `io.Copy` cannot bypass the stdout limit through `bytes.Buffer.ReadFrom`.
  Git runs as a process tree owned through `internal/proctree`: when the
  bound or the caller's context ends first the whole tree is terminated, and
  descendants a finished Git left in its group are swept, so no Git helper
  outlives `Run`. A caller of a command that changes something may pass
  `RunOptions.Recorder` (ADR-0083); it changes no result, and nil starts Git
  without one (`run_record_test.go`). The `RunError` classes are unchanged; a tree that cannot be
  emptied is joined into the cause. An unexported `resolveGit` is a test seam.
  Errors are `*RunError` with a class and exit code, never Git's stderr. File hashing reads workspace contents separately; these Git
  subprocess limits are not a global bound on files, memory or inspection
  time. Do not emit subprocess stderr as an event; callers own redaction and
  size limits when they expose validated paths as evidence.
- Compare both index entries and working-file existence, mode and content
  digests against a pre-execution snapshot, not just HEAD. Preserve unchanged
  pre-existing dirt as unchanged; further edits count. Return unique sorted
  paths. A rename appears as old-path removal and new-path addition.
  Reject unresolved index stages, submodules and unsupported filesystem
  entries. Hash a symlink's target text without following the final symlink.
- On Windows `Run` passes `-c core.longpaths=true` on every call
  (`fixedConfig`, ADR-0082): without it Git omits untracked files past
  `MAX_PATH` and still exits 0. Callers do not repeat it and nothing is
  written to config.
  Git's own path limit stays: on Git 2.51.2.windows.1 an untracked relative
  path of 4021 characters was listed, 4272 and 5025 were dropped with no error.
- Git for Windows opens a folder `dot.` as `dot`, lists nothing below it and
  exits 0, so on Windows `CheckNames` (`observe.go`) reads the real names:
  every snapshot (`observeIndex`, Gate and adapter alike), the working-tree
  count and attemptdiff's `Snapshot` do this. It covers wholly ignored folders,
  except in the count, which never includes them, and enters neither `.git`
  nor a symlink or junction. It also refuses a name that is not valid Unicode (a lone
  UTF-16 surrogate), which Git cannot open either. A folder that is gone when
  looked at again is skipped; any other error listing a folder, or telling
  whether an entry is one, fails closed. Do not
  replace it with a check of Git's listing.
- On Windows the count's one `status` call also lists ignored entries
  (`--ignored=matching`), and the name walk does not enter the folders an
  ignore rule matches (`ignoredFolders`). Do
  not skip a folder that only holds ignored files: Git may have missed a file
  there. If that listing fails, a plain `status` is counted and the walk
  enters every folder; the walk has its own
  3 s bound and reports `timeout` beyond it.
- `ConfinedPath` rejects absolute, empty, invalid UTF-8 and NUL paths, dot
  or parent segments, `.git` in any letter case, and symlink or non-directory
  ancestors. On Windows it also rejects a component Win32 would rewrite
  (trailing dot or space, reserved device name, a colon or a backslash; paths
  that are not valid UTF-8 are refused on every system), also
  for a path that is only in the index, so it is an inspection error, never
  silently skipped or read as its sibling; these names are ordinary elsewhere. Validate each listed path before inspection; do not replace
  this with string prefix matching. These checks handle untrusted Git paths
  but do not make concurrent workspace writes safe or provide a filesystem
  sandbox.
- Preserve two different observation scopes. `SnapshotNow`/
  `SnapshotAfter` serve adapter metadata: tracked and nonignored untracked
  paths are hashed, initially ignored contents are not read, and
  `IgnoredInventory` records bounded names/prefixes. Reobserve baseline
  paths even if they later become ignored. If a newly visible path was
  initially ignored, fail because its old content is unknown. `Capture`/
  `Changed` serve the F1.8 Gate: include ignored files so out-of-scope writes
  beneath ignore rules are visible. `Baseline.Head` is diagnostic context;
  the change list comes from snapshot comparison, not a HEAD-only diff.
- The Git guard knows no adapter: it returns `*GuardError` with a safe message and the adapter reports it under its own diagnostic code. Its cause is a `*run.GitControlChange` only when a change was observed, not when the guard could not look; the runtime reads that (ADR-0091). Keep this package free of adapter imports; the composition root passes `Guard` to the adapter as `agent.GitGuard`. Bypass and acceptance cases against `NewGuard`/`Verify`: `guard_bypass_test.go`; internals: `guard_test.go`; behaviour through an adapter: `internal/agent/claudecode/gitguard_test.go`.
- `gitstate` returns observations and errors, never a green/red scope
  decision. Runtime owns when the Gate baseline is captured and retains a
  successfully captured baseline across correction attempts; the Gate owns
  path rules, warn/deny results and bounded evidence. A failed inspection
  must not silently become an empty change list. The observations show
  differences during the interval, not which process authored them.
  Concurrent Shell or external writers can
  affect results. Scope checks happen after execution and neither prevent
  writes nor roll them back.

Read `docs/adr/0010-codex-process-and-observed-evidence.md` and
`docs/features/F1.2-first-coding-agent-adapter.md` for adapter evidence.
Read `docs/adr/0016-changed-files-scope-check.md` and
`docs/features/F1.8-changed-files-scope-check.md` for runtime Gate scope.
A change to snapshot meaning, ignored-path handling or path trust rules
affects both consumers and requires a feature spec and ADR where root policy
requires one.

## Choose regression tests

- `CanonicalWorkspace` refusals (except a non-absolute path) are `*WorkspaceError` with a `WorkspaceKind` compared via `errors.As`, never by message: `workspace_kind_test.go`.
- Workspace/HEAD failures, tracked/staged/untracked/ignored/deleted changes,
  dirty baselines, rename ordering and unsafe paths: `snapshot_test.go`.
- Whole-tree termination on timeout and cancellation: `run_tree_test.go`.
- Adapter nonignored baseline, ignored transitions and observed provenance:
  `internal/agent/codex/adapter_test.go`.
- Scope Gate rules, Git failure and warn/deny outcomes:
  `internal/gate/changed_files_test.go`.
- Baseline lifetime, correction attempts and cross-node workspace behavior:
  `internal/runtime/workspace_test.go`,
  `internal/runtime/changed_scope_integration_test.go`.

Run `go test ./internal/gitstate/...` before `make check`. For a snapshot
contract change, also run focused Codex, Gate and runtime suites. Update
this guide when an owner or contract changes.
