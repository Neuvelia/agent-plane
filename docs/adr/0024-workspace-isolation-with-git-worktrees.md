# ADR-0024 - Workspace isolation with Git worktrees and deterministic integration

**Status:** accepted (2026-11-16; Codex spike passed, see "Validation"); amended 2026-12-22 (Gate directories, #404; replaced directories, #425; mounts, #434); 2026-12-26 (what the run's Git commands may run and write)
**Follow-up:** ADR-0077 (F3.1b) changes decisions 3, 4 and 5 for nodes with `workspace_view: integrated` only
**Follow-up:** ADR-0106 (accepted 2027-01-01, implemented) changes in decision 3 when a unit is integrated, not in which order
**Date:** 2026-11-16
**Feature:** F3.1 (`docs/features/F3.1-workspace-isolation.md`)

## Context

F1.7 froze accepted runtime *values* but all Agents share one mutable checkout
(ADR-0015, ADR-0016). Consequences: a correction of unit C can overwrite files
produced by accepted unit B; unit-mode serializes same-checkout Agent cycles;
a rejected attempt has already written into the user's working tree; F1.8 only
detects out-of-scope changes after the fact. F3.1 must let parallel units edit
the same file without a filesystem race and keep unaccepted attempts out of the
result (roadmap acceptance criteria).

This decision changes workspace isolation, event semantics and which parts of
the user's repository the runtime writes to. All three are listed in
`AGENTS.md` as ADR triggers. The product owner accepted the recommended
defaults of the spec's open questions 1-9; this ADR records them as decisions.

Facts established by a spike on Git 2.43 (scratch repositories, not committed):

- `git worktree add` runs the `post-checkout` hook by default. With
  `-c core.hooksPath=/dev/null` and the controlled environment of
  `internal/gitstate` it does not.
- A repository-local filter driver (`filter.<name>.smudge`) **does run** during
  `git worktree add` even with a cleaned environment, no global/system config and
  hooks disabled. Overriding a *known* driver with `-c filter.<name>.smudge=cat`
  prevents it, but an unknown driver cannot be overridden.
- `git merge-tree --write-tree --merge-base=<base> <a> <b>` merges two commits
  into a tree object without a working tree or index. It exits 0 with the result
  tree on a clean merge and exits 1 with the tree plus the conflicted path names
  (`--name-only`) on conflict. It requires Git 2.38 or later.
- A tree can be committed and referenced from inside a linked worktree
  (`write-tree`, `commit-tree`, `update-ref`) without touching any branch, the
  source index or the source working tree.
- `gitstate.CanonicalWorkspace`, `Capture` and `Changed` work unchanged on a
  linked worktree root (where `.git` is a file) and report exactly the files
  changed inside that worktree.

## Decision

### 1. Mechanism: one linked Git worktree per isolated node run

An Agent node may set `config.isolation: worktree` (`none` default, absent means
`none`). The runtime creates a detached linked worktree at the run's base commit
before the node's first attempt and uses it as the effective workspace for the
Agent, its embedded Gate and the F1.8 baseline. The graph keeps naming only the
source repository; it never contains a worktree path.

The worktree lives for the whole node cycle, across correction attempts, so
F1.6 correction semantics ("correct what you wrote") are preserved. It is not
recreated per attempt.

`isolation: worktree` is valid only on a loop-enabled Agent that is enrolled in
`units`, because integration is triggered by the F1.7 accept-once transition.
Anything else fails preflight before `run_started`.

### 2. Base commit and dirty source

The base is the source HEAD resolved to a full SHA once at run start and
recorded in the trace. Preflight refuses a source with staged or unstaged
changes to tracked files (they would be silently absent from the worktree).
Untracked and ignored files are not carried over; this is a documented
limitation, not an error. No opt-out in v1.

### 3. Delivery: refs, never the user's tree

At acceptance the coordinator commits the worktree contents with the base SHA as
parent and stores it as `refs/agentplane/<run_id>/units/<ref-safe node>`.
Integration then runs in the coordinator, serially, in the existing
deterministic order (sorted node ID per round of a batch), using
`git merge-tree --write-tree` of each unit commit onto the current integration
tip with the base as merge base. The tip is `refs/agentplane/<run_id>/integrated`,
initially the base SHA.

Amendment (ADR-0106): a result is recorded when its node ends, so an accepted unit
is integrated while siblings may still work. To keep the order, it waits until
every isolated unit of the round with a lower node ID has returned its result.

No integration worktree is needed. The runtime never modifies the source branch,
index or working tree. The only writes into the source repository are linked
worktree metadata under its common Git directory and refs under
`refs/agentplane/`. The user merges the integrated ref manually; an
`--apply-to-source` flag is explicitly rejected for v1 because it mutates the
user's tree and needs its own consequence analysis.

A conflict leaves the tip at the last clean commit, emits conflicting paths
(bounded, with an omitted count), retains that unit's worktree and ends the run
`needs_intervention` (existing CLI exit 4). Accepted values and siblings are not
touched or rerun. There is no automatic resolution, rebase or semantic merge.

### 4. Isolated nodes start from the run base only

Every isolated node starts from the base SHA. Downstream isolated nodes do not
see upstream file changes; data between nodes still flows only through declared
ports (consistent with AGENTS.md rule 4). Making upstream files visible
(`base = run base + accepted upstream units`) is deferred to a follow-up, F3.1b.

### 5. Scope boundaries

v1 isolates Agent nodes only (loop-enabled Shell producers: follow-up F3.1c, ADR-0041 accepted). Standalone Shell, Gate and Human nodes keep the
source `cwd`/workspace and therefore do not observe integrated results. A Gate
embedded in an isolated worker's loop evaluates that worker's worktree.
Isolation is per node, not a graph-level default.

### 6. Scheduling

The effective workspace identity of an isolated node is its own worktree, so the
ADR-0015 rule "distinct linked worktrees remain concurrent despite a shared
common Git directory" applies without a new scheduler rule. An isolated node
does not conflict with a non-isolated Agent in the source checkout. Schema-7
declared-scope conflicts are not reported between isolated nodes.

### 7. Git hygiene (security-relevant)

All Git calls reuse the controlled invocation of `internal/gitstate`
(git resolved from PATH, structured argv, minimal environment, no system/global config,
`core.hooksPath=/dev/null`, `core.fsmonitor=false`, bounded time and output).
Hooks never run in runtime-created checkouts or snapshot commits.

Because an unknown repository-configured filter driver executes during
checkout and cannot be safely overridden, preflight **rejects** a source whose
local configuration defines any `filter.*.smudge`, `filter.*.clean` or
`filter.*.process`, with an actionable error naming the driver. It does not try
to blank drivers it can enumerate (that would silently change file content, for
example LFS pointers). Minimum Git version is 2.38, checked in preflight with a
clear error.

### 8. Storage root and lifecycle

Worktrees live under a runtime-owned root, mode `0700`, default
`os.UserCacheDir()/agentplane/worktrees`, overridable with
`--worktree-root PATH`. The root must be absolute and must not resolve inside
the source workspace (a worktree nested in the source would be observed by F1.8
snapshots and the source guard). The default is deliberately not
`.agentplane/runs`, which is cwd-relative and may sit inside the source repo.
Directory names derive from run ID and node-run ID, never raw node IDs; ref
names encode node IDs safely. Paths are confined and symlinks/pre-existing
targets refused. The runtime only ever removes paths it created in this run,
tracked by ID.

`--retain-worktrees never|failed|always` (default `failed`) decides removal.
Refs under `refs/agentplane/<run_id>/` are always kept: they are the deliverable.
Cleanup failure never changes run status; it is reported with the path.
Crash leftovers are not cleaned automatically; names carry an `agentplane-`
prefix so they are identifiable. Recovery and pruning belong to F3.3/F3.11. A
read-only `agentplane workspaces list` is allowed in v1 only if it is a small
addition; there is no `prune` in v1.

### 9. Source-workspace guard

A worktree is not a sandbox. When at least one isolated node ran, the runtime
takes a gitstate snapshot of the source at run start and compares it at run end.
A difference is an observed, unattributed `source_workspace_changed` fact with
bounded sorted paths. It never fails the run (the user may have edited the
checkout) and is never presented as enforcement. Confinement is F3.9.

### 10. Events

New typed, bounded facts, retained outside progress limits and deeply copied:
`workspace_prepared`, `workspace_integrated`, `workspace_conflict`,
`workspace_released`, `source_workspace_changed`. Order for an isolated accepted
unit: `gate_check` -> `return_envelope` -> `attempt_finished` ->
`workspace_integrated`. Operational failures emit no verdict and no envelope.
Payload contents are fixed by the feature spec's Observability section.

Event schema **11** carries these facts. This was decided by merge order, as
planned: the events task was first implemented against schema 9 and named
schema 10, but ADR-0023 (`value_recorded`) landed first and holds schema 10, so
these facts take the next free number. Both changes are additive; schemas 1-10
stay readable and consumers that ignore unknown types keep working.

Payloads (all bounded, validated, deeply copied, retained outside progress
limits, fsynced by the store like other non-progress facts):

| Event | Scope | Payload |
| --- | --- | --- |
| `workspace_prepared` | node run | `base_sha`, `mode` (`worktree`), `path`, `source_root` |
| `workspace_integrated` | accepted attempt | `unit_ref`, `unit_commit`, `integrated_ref`, `integrated_commit`, `changed_paths` |
| `workspace_conflict` | accepted attempt | `unit_ref`, `unit_commit`, `tip_commit`, `paths` (sorted, unique, <= 64, each <= 1024 bytes), `omitted` |
| `workspace_released` | node run | `action` (`removed`/`retained`), `reason`, `path`, `cleanup_error` (error class, only with `cleanup_failed`) |
| `source_workspace_changed` | run | `paths` (as above), `omitted`, `indeterminate` |

`reason` is a closed vocabulary: removed with `integrated` or `policy_never`;
retained with `policy_always`, `exhausted`, `conflict`, `error`, `cancelled` or
`cleanup_failed`. A path that cannot be represented (over-long, absolute,
parent traversal, invalid UTF-8) is counted in `omitted`, never dropped
silently (`events.BoundWorkspacePaths`). `indeterminate: true` means the source
could not be inspected and nothing is known; it never means unchanged, and it
carries no paths.

### 11. Code placement

Git worktree operations (create, snapshot commit, `merge-tree`, remove, ref
naming) go in a new package, `internal/worktree`, built on the shared
`gitstate` Git invocation. `internal/runtime` does not import it: it defines a
small consumer-owned interface and the CLI composes the concrete
implementation, as for Agent and Gate. The coordinator owns lifecycle state,
as it owns retry and acceptance state today. This section is guidance, not a
durable contract.

## Alternatives considered

### Alternative A: isolated checkout by `git clone --local` or file copy

Pros:

- No metadata written into the source's `.git`.
- Git metadata lives inside the sandbox-writable tree, which may matter for the
  Codex workspace-write sandbox (open risk below).

Cons:

- A clone has its own object database and refs; unit commits must be fetched
  back, adding a transfer step. A copy has no Git identity at all and F1.8
  baselines would need a synthetic repository.
- Larger disk cost on big repositories (unless hardlinked).
- Filters run on clone checkout as well, so it does not solve the filter risk.

Kept as the **documented fallback** if the Codex spike fails.

### Alternative B: shared checkout with stronger detection

Pros:

- No new lifecycle or storage.

Cons:

- Does not meet the roadmap criterion (parallel same-file edits, unaccepted
  attempt not reaching the main workspace). Detection after the fact cannot
  undo a write. This is the current F1.7/F1.8 state.

### Alternative C: apply accepted units directly to the user's branch/working tree

Pros:

- The user sees results immediately; no manual merge.

Cons:

- Mutates the user's tree, conflicts with their uncommitted edits, hard to
  reverse, and a conflict mid-run leaves a half-applied tree. Rejected for v1.

### Alternative D: integrate in a dedicated integration worktree with `git merge`

Pros:

- Familiar mechanism; a downstream Shell/Gate could run in the integrated tree.

Cons:

- Needs a second checkout and working-tree merge state to clean up after
  conflicts. `merge-tree --write-tree` gives the same result without any working
  tree. Revisit with F3.1b if downstream nodes must run against the integrated
  tree.

### Alternative E: blank known filter drivers instead of rejecting repositories

Pros:

- Works on LFS repositories.

Cons:

- Unknown drivers cannot be enumerated reliably across config includes, and
  blanking silently changes checked-out content. Rejection is conservative and
  actionable; it can be relaxed later by an explicit decision.

## Consequences

### Positive

- Real parallelism for isolated units and no file-level interference between
  them. The ADR-0015 consequence "shared files may change under accepted
  siblings" no longer applies to isolated units.
- Unaccepted attempts never leave their worktree; the user's tree is untouched.
- Deterministic, conflict-explicit integration with auditable commits.
- Reuses existing Git helpers, scheduler rules and F1.8 baselines.

### Negative / trade-offs

- Worktree metadata and `refs/agentplane/*` appear in the user's repository.
- Fresh worktrees lack untracked/ignored build inputs such as `node_modules`.
- Repositories with filter drivers (notably LFS) and Git older than 2.38 are not
  supported in v1.
- No downstream file visibility; pipelines that need it wait for F3.1b.
- Standalone Shell/Gate nodes cannot yet verify the integrated result.
- Disk usage grows with concurrent isolated nodes; no quota.
- Crash leftovers need manual cleanup until F3.3/F3.11.
- Still not a sandbox: absolute-path writes escape. The source guard only
  detects.
- Linux and macOS only.
- The agent cannot stage or commit inside its worktree: the Codex sandbox cannot
  write the gitdir that lives in the source `.git` (`git add` exited 128). The
  coordinator snapshots from the host, so nothing depends on it, but Agent task
  text must not ask the agent to stage or commit.

## Compatibility and migration

Existing graphs are unchanged: `isolation` is optional, schema_version stays 0,
and the semantic hash includes the field only when present. Existing event
streams, the run store (JSONL stores `event_schema_version` per event, ADR-0019)
and the desktop reducer are unaffected; new types are additive. CLI envelope
version stays 1 with an optional `workspace_isolation` object. F2.9 and the
loopback API need no change.

## Validation

Deterministic, temporary Git repositories with a fake adapter and explicit
barriers (no sleeps): parallel same-file edits; scoped retry writing to a
sibling's path with real files; deterministic integration over 20 runs;
conflict handling and exit 4; hostile node IDs in paths and refs; hooks and
filter-driver rejection (a canary file proves neither ran); dirty-source,
missing-HEAD, old-Git and unsafe-root preflight; retention table; cancellation;
source guard; schema round-trip with old fixtures; `go test -race ./...` and
`make check`.

**Acceptance gate for this ADR (passed 2026-11-16; result recorded in
`docs/validation/F3.1-codex-worktree-spike.md`: codex-cli 0.163.0, Apple Git
2.50.1, every PASS check green, `git add` blocked as above). Prepared in
`docs/validation/F3.1-codex-worktree-spike.md` with
`scripts/spike-f3-1-codex-worktree.sh`):** a short authorized spike with a
real installed Codex CLI in a disposable repository, recorded under
`docs/validation/`, must show that Codex's workspace-write sandbox can run in a
linked worktree whose gitdir lives in the source's `.git`, and in particular
that its own `git status`/`git diff` calls do not fail. If it fails, switch the
mechanism to Alternative A (same lifecycle and integration contract) and amend
this ADR before implementation. The status stays `proposed` until then.

Outcome: the linked-worktree mechanism is kept; Alternative A stays a documented
fallback only. Residual risks not covered by the spike: other Codex versions and
platforms (Linux was not run), very large repositories, and LFS (rejected in
preflight).

## Amendment (accepted, 2026-12-22): directories of the embedded Gate

**Decided by:** the owner, #404 D1 = A.

**Why.** Decision 1 gives the embedded Gate the worktree, but a Gate `cwd` or `workspace` was mapped by comparing path
text. A tracked symlink whose target is an absolute path of the source checkout is textually inside the repository and
is checked out unchanged, so the Gate judged the source instead of the candidate.

**Change.** The directories an isolated Agent's Gate names follow the rule ADR-0041 set for Shell nodes: resolve symlinks
in the source, require a directory of the base commit, use the same path in the worktree, otherwise fail preflight
naming the node and the key. The Agent's own `workspace` is unchanged: it must be the repository root.

**Consequences.**

- Refused now, accepted by preflight before: a Gate directory that is untracked, ignored, empty or missing in the source
  (including one the Agent was expected to create), a file, `.git`, a dangling symlink, and a symlink inside the
  repository that leads out of it.
- A Gate directory behind a symlink is fixed when the run starts. An Agent that retargets a relative symlink in its
  worktree no longer moves the Gate.
- Not covered by this amendment: an Agent that replaces the directory itself with a symlink during its attempt.
  Preflight cannot see it. The next amendment (#425) decides it.
- No graph schema, semantic hash, event or CLI envelope change.

## Amendment (accepted, 2026-12-22): directories replaced during a run

**Decided by:** the owner, #425 D1 = A. It applies to isolated Agent and Shell nodes (ADR-0041).

**Why.** Preflight resolves the mapped directories once. A producer or a Gate command could then replace the directory, a
parent of it or the worktree root with a symlink to the source checkout. Reproduced on Linux: a `test_command` passed in
the source, the next Shell attempt deleted files there, and the snapshot's `git add --all` staged the user's files.

**Change.** Every mapped directory of the node (Agent `workspace` or Shell `cwd`, and the Gate's `cwd` or `workspace`)
must still be the worktree's own:

- before every producer attempt, which also covers the changed-files baseline and the first diff snapshot;
- after the producer, before the diff capture and the Gate;
- before the snapshot of an accepted unit.

The worktree root alone is checked before the secret scan opens and reads its window, in `Snapshot`, and before `Remove`;
`Create` checks the directory that holds all worktrees. Integration uses only the source's object database and refs, never
the worktree, so it needs no check.

A directory is replaced when the root no longer resolves to itself, when a component below the root is a symlink, wherever
it points, or when the root's `.git` file is missing or no longer has the contents Git wrote. The last rule is part of the
same outcome: a `.git` file that names the source makes `git add --all` write the source index without any symlink.

**Failure.** An `executor` failure with the diagnostic code `E_WORKSPACE_REPLACED` and an error that names the node and the
key. It is not a verdict and is not retried, also not on the next tier of `loop.tiers`; a cancelled run stays cancelled.
Before the Gate or a producer the attempt ends with `execution_error`. Before the snapshot the attempt is already accepted
and its values stay recorded, as for every snapshot failure. When the producer failed by itself, which a replacement often
causes, the error reports the replacement first and keeps the original error. An attempt ended by a cancellation, a
timeout or an abandoned executor keeps that outcome: the typed cause decides it (ADR-0028). A retry after a timeout is
stopped before it starts; after a last timed-out attempt nothing more runs in the worktree, so the node stays failed with
`timeout` and the replacement is not reported. The worktree is retained for inspection
(`error`); with `--retain-worktrees never` a replaced root is not removed and is reported as `cleanup_failed`.

**Consequences.**

- Refused now, possible before: a unit that turns a mapped directory or a parent of it into a symlink, even to another
  place in its own worktree.
- Unchanged: symlinks anywhere else in the worktree, and a mapped directory that was deleted, recreated or became a file.
  It leads nowhere else: a process started there fails by itself, and a snapshot records the change.
- The check and the use are two steps. A process that outlives its attempt can replace the directory in between.
- Not covered: a symlinked file inside the directory and absolute paths to the source.
- Not covered: changes to the worktree's Git metadata in the source's `.git/worktrees/<id>`. With its index replaced by a
  link to the source index, the snapshot stages into the source index (reproduced).
- Not covered by this amendment: a mount inside the worktree. It does not stop the node, unless it covers the root or `.git`. The
  next amendment (#434) keeps the cleanup from deleting through it.
- Only confinement closes these gaps (F3.9).
- An Agent adapter collects its own evidence before the runtime can check. Through a replaced root it only reads the
  source, and that evidence is dropped.
- No graph schema, semantic hash, event schema or exit code change. The diagnostic code is new.

## Amendment (accepted, 2026-12-22): mounts inside a worktree

**Decided by:** the owner, #434 D1 = A. It applies to isolated Agent and Shell nodes (ADR-0041).

**Why.** `git worktree remove --force` deletes recursively and crosses mount points. With a directory bind-mounted into the
worktree, Git emptied that directory and then failed with a busy mount point (reproduced on Linux). The same command
deletes the worktree's Git directory, `.git/worktrees/<id>` of the source, in the same way. Root is not needed to mount:
ordinary users can with FUSE (`fusermount3`) and on macOS with `hdiutil`.

**Change.** Directly before that Git command, `Remove` lists the mount points. When one is the worktree root, the
worktree's Git directory as recorded at creation, or lies below either, nothing is deleted: the worktree is kept, and the result names the mounts, the last mounted first, and the steps by
hand: unmount, check that nothing is left, only then delete. AgentPlane never unmounts anything. The node is not stopped
and its result does not change (option B was rejected), with one exception that #425 already made: a mount over the
worktree root or its `.git` file changes that file, so it ends the node with `E_WORKSPACE_REPLACED`. Mounts above the
worktree, such as a tmpfs `/tmp`, are normal. The mounts are also listed once before the root is resolved, because a dead
FUSE or network mount over it looks like a replaced root or blocks.

- **Linux:** `/proc/self/mountinfo`. Device numbers do not work: a bind mount from the same file system has the same one.
  Paths are compared by component after their octal escapes are decoded. The kernel lists them relative to the root
  directory of the process, so a container or chroot needs nothing special.
- **An unreadable table refuses.** A missing `/proc`, a line in an unknown format, an empty table and one above 64 MiB all
  keep the worktree; the advice names which it was. Runs stay usable on such a host, because a cleanup failure never changes a status; the cost is one
  reported worktree per removal. The alternative, to delete anyway, risks the user's files.
- **macOS:** `getfsstat` through `golang.org/x/sys`, already a dependency. The root keeps the letter case and
  the Unicode form the user typed, the kernel reports what is on disk. A mount therefore also counts when its path has a
  component with the name of the worktree, which is ASCII and holds the random run and node run IDs. At first it was only compiled and vetted; since 2026-12-31 a test tries it on macOS with a real disk image (#703).
- **Windows and other systems:** no check. Junctions and mounted volumes belong to ADR-0082.

**Reporting.** `workspace_released` keeps the reason `cleanup_failed`; its `cleanup_error` is the new class
`mount_check_failed`, or `remove_timeout` as before. The event schema is unchanged: the field was never a closed
vocabulary, and mount points stay out of events. The run result carries the instructions: the CLI prints them in place of
its general advice to delete by force, and `--json` has the new optional field `cleanup_advice` in
`workspace_isolation.retained[]`. The refusal to remove a replaced root (#425) has it too, still with the class
`remove_failed`: a forced removal by hand deletes what the root leads to when a copy of the `.git` file is there
(reproduced). It is absent in every other case. The CLI envelope version stays 1. An API client sees the
class and the path of the worktree, not the mount point.

Note 2027-01-01 (#699): `cleanup_error` has one more class, `process_alive`: on Windows the worktree was kept because a process started in it may still run. It comes before `remove_timeout`; the field is still an open set, so the event schema is unchanged.

**Consequences.**

- The check and the removal are two steps. A process that is still running can mount in between, and Git then deletes
  through that mount. Git has no option against it, and an own recursive delete is no replacement (decision 8). When Git
  fails, the mounts are read again, so that the user is not told to delete by force over a mount, also when they can no
  longer be listed. Git has then usually dropped the registration, so the advice is to delete the rest by hand.
- Mounts made in a producer's own mount namespace are not visible to AgentPlane, and Git does not cross them.
- A snapshot still records the files behind a mount as the unit's own, and a producer can write through it. Only
  confinement closes that (F3.9).
- A worktree that is kept for another reason (`failed` or `always`) is not checked, and its report carries no warning
  about mounts: whoever deletes it by hand must look for them.
- Git metadata a producer rewrites to name another directory is still not detected, as in the previous amendment.

## Amendment 2026-12-26: what the run's Git commands may run and write

Implemented as recommended; owners may object in review. It applies to isolated Agent and Shell nodes.

**Why.** Preflight checks the repository once. Units, Gates and the user act on the same repository and its
configuration afterwards, so each later Git command must hold its own preconditions.

**Configured commands.**

- The filter refusal of decision 7 is repeated directly before `Create` writes files, before `Snapshot` stages and
  before `Integrate` merges. `Create` adds the worktree with `--no-checkout`, reads the configuration again from inside
  it (a conditional include can give the worktree settings the source root does not have) and only then writes the files
  with `reset --hard`. `Create` removes a worktree it cannot finish (a refusal, a failed or a cancelled checkout), also
  when the run is being cancelled, bounded by the timeout of a mutating command; when that removal fails, the error
  names the path.
- Git never runs a configured merge driver. A `merge.<name>.driver` key is refused by preflight, so that no unit works
  for a result that cannot be integrated, and again before `Integrate`. Plain Git has no option that ignores drivers
  without knowing their names. A repository with a merge driver, accepted before, now needs `isolation: none`.
- Both refusals use the code `filter_driver`. Driver names are read NUL-separated, so a name with a space is refused too.
- A refused `Snapshot` or `Integrate` fails the node as before (`E_WORKSPACE_SNAPSHOT`, `E_WORKSPACE_INTEGRATE`), and
  the worktree is retained.
- The check and the Git command are two steps: a process still running can change the configuration in between.

**Refs of a run.** Every `update-ref` of a run ref uses `--no-deref`, and `Snapshot` and `Integrate` refuse a ref of
the run that is symbolic. The runner creates plain refs only.

**Removal.** `Create` (and `Adopt`) store the worktree's `.git` file and the `gitdir` and `commondir` files of its
metadata directory. `Remove` compares them, and that the metadata directory is still a plain directory at its place,
before it asks Git to delete anything. On a difference the worktree is kept and reported (`directory_replaced`,
with cleanup advice). A missing worktree directory or metadata directory is left to Git, which then deletes nothing
of them. As with mounts, the check and the removal are two steps.

**Integration tip.** `Integrate` is given the commit the run last recorded for the integration ref (none before the
first unit; at a resume, the kept tip of the log) and builds on nothing else: a ref that is elsewhere, or gone, is
refused and left unchanged, and the compare-and-swap expects that same value. The ref update is the last step of
`Integrate`, so a failure before it leaves the ref where the log says it is. Accepted values and unit refs stay.

**Nested `.git` entries (the Git control-file guard of ADR-0051, so also without isolation).** The guard also fails
the run when a `.git` entry (any letter case) appears anywhere below the workspace, ignored folders included: it makes
Git read another repository there. The walk lists directories only, follows no link, does not enter `.git`, passes over
folders this user may not list, and fails closed above 2,000,000 entries (measured: about 40 ms for 55,000 entries on
Linux ext4, twice per attempt). A `.git` that a concurrent Shell node or the user creates inside the workspace during a
guarded attempt fails it too. Entries that existed before and were changed are not covered, and neither are adapters
without the guard (Codex) or Shell nodes.

**Stored objects.** The merge, commit, staging and comparison steps of `Snapshot` and `Integrate` run with
`GIT_NO_REPLACE_OBJECTS=1`: they build on the objects the recorded ids name. Known limit: `Create` still checks out
through `refs/replace`, because a repository may use replacements on purpose; where the base commit's objects are
replaced, the unit's snapshot records the checked-out content as the unit's own change.

**Owners may object in review.**

- A merge driver that is defined and not used by any attribute is refused too. Deciding which drivers a merge would use
  is not reliable before the merge. Only the repository's own configuration counts; global and system configuration are
  not read.
- The nested `.git` rule applies to every adapter that has the guard, with or without isolation. It holds for the attempt
  that saw the entry appear: the entry stays on disk and the next run takes it as its baseline, so the failure message
  asks to delete it before running again.
