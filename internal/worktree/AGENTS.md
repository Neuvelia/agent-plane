# Worktree isolation guidance

The root `AGENTS.md` applies here. This file adds rules for
`internal/worktree/`, the Git operations behind F3.1 workspace isolation
(ADR-0024). The package creates, snapshots, integrates and removes linked
worktrees. It does not schedule, decide acceptance or emit events: the runtime
owns lifecycle state and reaches this package through a consumer-owned
interface that the CLI composes. A worktree is a separate directory, not a
sandbox.

## Find the owner

| Concern | Start here |
| --- | --- |
| Source/root validation, base commit, Git version, dirty-tracked, submodule and filter-driver rejection | `preflight.go` |
| Root directory, `Create`, `Snapshot`, handle ownership | `worktree.go` |
| Whether a worktree directory was replaced: root, `.git` file, symlinked component (#425) | `replaced.go` |
| `Remove` and the report of its failure | `remove.go` |
| Base paths that the volume of the worktree root holds as one (`case_collision`, ADR-0082 §5): folding in `casefold.go`, the volume question in `volumecase_*.go` | `casefold.go` |
| Windows retries after a failed Git removal: confined delete, targeted deregistration (ADR-0082 section 4) | `confined.go` |
| The temporary worktree of a golden patch: its preflight and `ApplyPatch` (F1.4c) | `golden.go` |
| The `.git` file and metadata links `Remove` compares with what was stored | `links.go` |
| Taking over a worktree of an earlier process (F3.3 T6) | `adopt.go` |
| Which registration in the source repository is that of a directory, and the comparison of paths (ADR-0095 B1) | `registration.go` |
| Windows removal of an adopted worktree: directory first, registration last (ADR-0095 B3) | `adoptedremoval.go` |
| The port that ends processes before a removal (ADR-0082 section 4) | `processes.go` |
| Integration and unit refs at resume: reading, locks, compare-and-swap reset | `resume.go` |
| Mounts inside a worktree or its Git directory, checked by `Remove` (#434) | `mounts.go`; mount table in `mounts_linux.go`, `mounts_darwin.go` |
| Three-way integration with `merge-tree --write-tree`, conflict paths, refusal of a unit outside its rules | `integrate.go` |
| What integration would deliver, staged privately (F3.9a T7) | `delivered.go` |
| Downstream views: the run base plus upstream units, each merged against its own base, on a view ref (F3.1b, ADR-0077) | `view.go` |
| Source repository of a Shell `cwd` (F3.1c); base-commit directory of a Shell `cwd` and of any embedded Gate directory (#404) | `directory.go` |
| Refusal of configured filter and merge drivers | `drivers.go` |
| Safe ref names under `refs/tarmind/` | `refs.go` |
| What a repository holds of runs, which refs hold a commit, deleting a ref of a run (`runs worktrees`, ADR-0095) | `survey.go` |
| What an adopted worktree holds, read through a private index and object directory (ADR-0095) | `contents.go` |
| The walk that finds what Git's listings leave out (ADR-0095) | `tree.go` |
| Typed, actionable, Git-text-free errors | `errors.go` |
| The single hardened Git runner | `internal/gitstate/run.go` |

## Preserve these contracts

- A Git command that changes something runs with `Source.mutating()`, so that a
  stored run records its process (ADR-0083); a read-only one never does. Add a
  new command to the table of `record_unix_test.go`. `Source.Recorder` is set by
  the caller per unit; this package knows no node and no record.
  Exception: `DeleteRef` (`runs worktrees`) belongs to no running unit and no
  run record is open for it, so it records nothing and is not in the table.
- A read that decides what may be deleted goes through `inspect` and
  `inspectionOptions` (`survey.go`), so that the repository's configuration
  neither hides a difference nor starts a program.
- Every Git call for a source runs under `Source.context(ctx)`, which passes the
  line endings of the source (ADR-0082 section 1a). A forgotten one fails
  silently, and only on Windows. Code that copies a `Source` must copy
  `LineEndings`.
- Start Git only through `gitstate.Run`. Never add a second way to run it, never
  forward the caller's environment, and never put Git's stderr in an error,
  event or terminal message; it is repository-controlled text.
- Refuse, in `Preflight`, repositories that configure `filter.*.smudge|clean|
  process` or `merge.*.driver` (including through `include.path`). Checkout and
  merge execute them even with a cleaned environment and hooks disabled, and an
  unknown driver cannot be overridden safely. Repeat the refusal (`drivers.go`)
  directly before every Git command that would run one: the two steps of
  `Create` (in the source, then in the new worktree), `add` in `Snapshot`,
  `merge-tree` in `Integrate` and `BuildView`,
  `apply` in `ApplyPatch`. Report driver names only, never commands. Hooks
  stay disabled by the runner.
- A `Create` that fails after `worktree add` removes the worktree (`discard`),
  also under a cancelled context. Merge, commit, staging and diff commands of a
  unit run without `refs/replace` (`Source.stored()`).
- Preflight is read-only and creates nothing. It rejects a dirty tracked source
  (worktrees start from HEAD), submodules, bare or missing-HEAD repositories,
  Git older than 2.38, and a worktree root that resolves inside the source.
  Untracked and ignored files are not carried into a worktree; that is a
  documented limitation, not an error.
- `Directory` accepts only a directory that is a tree of the base commit after
  symlinks are resolved in the source. Do not relax it to a lexical check: a
  tracked symlink with an absolute target would lead a worktree back to the
  source checkout.
- `CheckDirectory` proves that a mapped directory is still the worktree's own.
  `Snapshot` checks the root and the `.git` file first, because `git add --all` in
  a replaced root writes the source index; `Remove` and `Create` refuse a
  redirected path. Check before any new Git command that runs in a worktree. A
  missing directory is not a replacement. A process still running can defeat the
  check. It does not see changed metadata in the source's `.git/worktrees/<id>`
  or a mount inside the worktree.
- `Remove` hands a worktree to Git only while its `.git` file and the `gitdir`
  and `commondir` of its metadata directory are as stored at creation or
  adoption, and that directory is a plain one at its place (`links.go`).
- After a failed Git removal, Windows alone deletes the directory itself
  (`confined.go`): only through `os.Root` on the worktree root, only the created
  path, after repeating the lock, identity and link checks on every retry.
  Nothing there counts as removed only under the root Git ran in; the root,
  mount and link checks also precede the targeted removal. Never
  follow a link, never `git worktree prune`; the only other Git command is a
  `worktree remove` of that path while Git still lists it.
- An adopted worktree on Windows goes the other way round (`adoptedremoval.go`): the
  directory with the same confined removal and checks, then its registration, so that
  a removal that was stopped can still be proven. It deletes only the directory whose
  identity `Adopt` remembered, and drops a registration only when it is unlocked and
  unchanged, Git lists no second one at the path, and nothing is there in the same root.
  Git deletes at the path it has stored, so keep the check of that path last, directly
  before Git. It does not close the race: a directory that appears there while Git runs
  can be deleted (ADR-0095, implementation note). Without its registration the directory is kept.
- `Remove` refuses a worktree with a mount in it, over its root or in its
  `.git/worktrees/<id>` (as recorded by `Create`), and one whose mounts cannot be
  listed: Git deletes both directories through a mount. Keep `refuseMounts`
  directly before the Git command and also before `redirected`, never unmount, and never advise a forced
  removal before unmounting. Mount points are untrusted text: quote them and put
  none into a command. A mount made after the check still defeats it, and Windows
  has no check.
- `Remove` ends the processes of the worktree through `Processes` before it
  checks or deletes anything, and keeps the worktree on an error. `cmd/tarmind`
  implements it (`worktreejobs.go`), for Windows only.
- Worktree directories are named only from validated run and node-run IDs
  (`[A-Za-z0-9-]{1,64}`), never from graph-controlled text. Refuse an existing
  or symlinked target. The root is created 0700 and an existing root must be a
  real, non-group/other-accessible directory. On Windows the mode is an owner
  and an access list instead (created by `internal/privatedir`, checked in
  `root_windows.go`), the directory name is a hash
  of the same IDs (`names.go`), and Preflight refuses a base tree whose longest
  path does not fit `MAX_PATH` below the root.
- Resolve paths with `canonpath.Resolve`, never `filepath.EvalSymlinks`, which
  fails on a Windows junction. Compare only canonical paths, and treat every
  `canonpath.IsLink` entry as a symlink. `Preflight` refuses a network share:
  it can name a local directory, so containment could not be checked.
- Refs are written only under `refs/tarmind/<run>/` and only through
  `UnitRef`/`IntegratedRef`. A unit ref is a sanitized prefix plus a hash of the
  raw node ID (a ref path component is limited to 255 bytes; enrolled node IDs
  may reach 256). `Snapshot` and `Integrate` validate refs against the exact
  pattern before use, refuse a symbolic ref, and every `update-ref` uses
  `--no-deref`.
- `Delivered` equals what `Snapshot` would deliver: both stage with `stage`,
  `Delivered` into a private index copy (modification time kept, never split) and
  a private object directory with the repository's objects as alternates. It
  writes nothing into the worktree, its metadata or the repository, and compares
  with the base commit, never `HEAD`. Do not replace the staging with a
  comparison of the worktree's own index.
- A `Unit` with rules is refused before `update-ref` when a path outside them
  differs between the base and the unit, or between the tip and the merged tree.
  Keep both comparisons: a merge follows renames of other units. nil rules
  restrict nothing; empty rules allow no change.
- `Snapshot` never moves a branch and never touches the source index or working
  tree; it excludes ignored files and rejects nested repositories. `Integrate`
  uses `merge-tree`, so it needs no working tree, never auto-resolves a
  conflict, reports at most 64 sorted paths plus an omitted count. It builds
  only on the tip its caller last recorded and advances the ref with
  compare-and-swap as its last step.
- `Remove` accepts only a live `*Handle` created or adopted by the same
  `Manager`. It never takes a path. `Adopt` derives the directory from the run and
  node-run IDs and returns a removable handle only when the metadata in the
  source repository carries the name of the node run and names the directory
  back, and the `.git` file, if it is still there, names that metadata; keep it
  failing closed. `Inspect` asks the same without creating anything. No lock
  file is ever deleted.
- A ref is removed only by `ResetIntegration`, on a resume that keeps no unit:
  otherwise refs stay, as they are the run's deliverable.
- Keep the package free of runtime concepts (nodes, attempts, events). Add them
  in `internal/runtime`, not here.

Read `docs/features/F3.1-workspace-isolation.md`,
`docs/adr/0024-workspace-isolation-with-git-worktrees.md` and
`docs/validation/F3.1-codex-worktree-spike.md` before changing a contract.

## Choose regression tests

- Preflight rejections and read-only behavior: `preflight_test.go`.
- Root permissions, create, hooks, hostile IDs, snapshot, removal and the
  `gitstate` linked-worktree check: `manager_test.go`.
- Replaced directories, roots and `.git` files: `replaced_test.go`.
- The removal order of adopted worktrees: `adoptedremoval_test.go` on every system (it sets `directoryFirst`),
  `adoptedremoval_windows_test.go` with a locked file and other spellings of a path.
- Mounts: `mounts_test.go` through the `mountPoints` seam, `mounts_linux_test.go`
  for the parser and real bind mounts, `mounts_darwin_test.go` for real disk
  images. Mount only throwaway directories, through `testenv.BindMount` or
  `attachImage`, which unmount before temporary directories are deleted.
- Integration, conflicts, bounds and determinism: `integrate_test.go`.
- Delivered changes and the refusal of out-of-rules units: `delivered_test.go`, `delivered_snapshot_test.go`.
- Shell `cwd` and Gate directory mapping, symlink and traversal refusals: `directory_test.go`.
- Windows owner, access list and path limit: `root_windows_test.go`, `names_test.go`.
- Base paths that differ only by case: `casefold_test.go` with an injected volume answer, `casefold_native_test.go` and
  `casefold_darwin_test.go` on a real disk, `casefold_advice_test.go` for the steps the refusal gives.
- Junctions, letter case and files behind a link: `links_test.go`, `links_windows_test.go`.
- Which Git commands of a unit are recorded: `record_unix_test.go`.
- Ref naming against real `git check-ref-format`: `refs_test.go`.
- Runner environment, limits and error classes: `internal/gitstate/run_test.go`.

Tests use temporary Git repositories and a plain-Git oracle (`helpers_test.go`).
Canary files prove that hooks and filter drivers did not run; keep a control that
proves the canary would fire without the protection.
