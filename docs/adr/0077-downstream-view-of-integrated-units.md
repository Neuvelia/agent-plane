# ADR-0077 - Downstream view of integrated units

**Status:** proposed; decisions given by the owner on 2026-12-29, confirmed by merging
**Date:** 2026-12-17
**Feature:** F3.1b (`docs/features/F3.1b-downstream-file-visibility.md`)

## Context

ADR-0024 integrates accepted isolated Agent units onto `refs/tarmind/<run_id>/integrated` and never
touches the user's branch, index or working tree. Its decision 4 starts every isolated node from the
run base, and decision 5 leaves Gate, Shell and Human nodes in the source checkout. No downstream node,
isolated or not, can read the files its isolated upstream produced, so a "workers, then run the tests"
pipeline cannot be built in one run. ADR-0024 defers the fix to F3.1b (`base = run base + accepted
upstream units`); ADR-0041 alternative C names the same need.

This decision changes workspace isolation, event semantics and what the runtime writes into the user's
repository (refs and worktree metadata only): `AGENTS.md` ADR triggers. F3.1c (#189, ADR-0041) enrolls
and isolates Shell loop producers (implemented); its units are upstream units like Agent units, and this ADR
changes no unit enrollment.

**This ADR amends ADR-0024 decisions 3, 4 and 5 for nodes with `workspace_view: integrated` only.**
ADR-0024 is unchanged for every other node. Decision 3 changes because the unit commit's parent and
merge base become the node's view commit; decision 4 because the node no longer starts from the run base;
decision 5 because a standalone `command` Gate or non-loop Shell gets an ephemeral worktree instead of the
source checkout. ADR-0024 gets a follow-up note pointing here when this ADR is accepted.

## Decision

1. **Base of a downstream node.** The run base commit plus the accepted and integrated isolated units the
   node depends on through edges, transitively. The view commit is built by merging those units in the
   ADR-0024 acceptance order restricted to that set, each unit onto the view tip against **its own
   recorded merge base**: the run base for a unit created at the run base, its view commit for a unit
   created from a view. The runtime records that base with the unit. The result is stored at
   `refs/tarmind/<run_id>/views/<ref-safe node>`; the integrated ref does not move. Edges are data
   dependencies (AGENTS.md rule 4), so unrelated isolated siblings are not visible.
2. **Who gets the view, opt-in** via `config.workspace_view: integrated` (owner decision 2026-12-29;
   absent means today's behaviour). (a) An isolated Agent starts its worktree from the view
   commit; its unit commit's parent and integration merge base are the view commit. (b) A standalone
   `command` Gate or a Shell without `loop` gets an ephemeral worktree at the view commit, removed
   afterwards, read-only by convention; it must set an absolute `cwd` inside the source repository, which
   is remapped into the view. A loop-enabled Shell is rejected in preflight (F3.1c). Human nodes get no
   view, and a view is not made read-only on the filesystem: what a Shell or Gate writes there is discarded
   (owner decisions 2026-12-29).
3. **Conflicts.** A conflict between two upstream writers is reported at the second writer's integration
   (ADR-0024). A conflict while building a view is a defensive path: the node does not start, no view ref
   is created, and the run ends `needs_intervention` with sorted, bounded paths. One conflict model.
   Known limitation: conflicts are checked on the global integrated ref, so an ancestor A of node N can
   conflict with an isolated sibling S outside N's view; A then fails and N is blocked although its view
   excludes S. Per-view integration is not part of this decision.
4. **Events.** Schema 27 adds optional fields to the ADR-0024 isolation events (view commit, view ref and
   upstream units on prepared, `stage: view` on a conflict, a view marker and the `view_completed` reason on
   released). `base_sha` stays the run base.
5. **Platform and limits.** Linux and macOS only, like F3.1. A view is not a sandbox: writes into it are
   discarded and never integrated; confinement stays with F3.9, whose `paths.write` limit and whose secret
   scan apply to the directory in the view.
6. **Resume.** A run of a graph with views is refused with `E_RESUME_WORKSPACE_VIEW` before anything is
   written: a resume does not rebuild views or unit merge bases. For the same reason a hangup cancels a
   `--resumable` run of such a graph instead of suspending it (ADR-0091).
7. **Cleanup.** `runs worktrees` (ADR-0095) treats view refs as refs of the run and compares a view worktree
   with its view commit.
8. **Golden proof (F1.4c, ADR-0067).** The golden patch of a node with a view is applied and checked in a
   temporary worktree at the view commit, not at the run base, so the proof starts from the files the
   attempts of the node start from.

## Alternatives considered

### Alternative A: merge accepted units to the user's branch

Pros:

- Downstream nodes read the real checkout; no extra worktree.

Cons:

- Mutates the user's tree and conflicts with uncommitted edits; hard to reverse; a conflict mid-run leaves
  a half-applied tree. This is ADR-0024 alternative C, rejected for the same reasons.

### Alternative B: give downstream nodes only the integration ref path

Pros:

- Smallest runtime change; the node does its own `git checkout`.

Cons:

- Moves isolation work onto every graph author, runs Git (with hooks and filters) in an environment the
  runtime does not control, and makes the view depend on the global tip instead of the node's dependencies.

### Alternative C: automatic view for all downstream nodes

Pros:

- No new graph key; "just works".

Cons:

- Silently changes which files existing graphs read and so their output; breaks "the graph is the
  contract" and the unchanged output of existing graphs. A later default flip needs its own migration ADR.

## Consequences

### Positive

- "Workers then verify" pipelines work inside one run, with deterministic, conflict-explicit views and the
  user's tree untouched.
- Reuses ADR-0024 mechanisms (`merge-tree`, refs, controlled Git, retention).
- Existing graphs, hashes and event streams are unchanged.

### Negative / trade-offs

- More refs under `refs/tarmind/<run_id>/views/` and more worktrees; disk grows with consumers.
- Fresh worktrees lack untracked and ignored inputs such as `node_modules` (ADR-0024 trade-off), which
  directly affects a Shell running tests in a view.
- An extra merge step before a node starts and a new failure point before downstream execution.
- Read-only is a convention only; a Shell write into the view is silently discarded.
- A downstream node can be blocked by an ancestor's conflict with a sibling outside its view (decision 3).
- `runs prune` does not remove view refs or worktrees (it never touches `refs/tarmind/*`).
- A run of a graph with views cannot be resumed.
- Code impact: the ref pattern gains `views/`, integration takes an explicit merge base (a missing tip
  still starts at the run base), and retention gains a release reason for succeeded views.

## Compatibility and migration

`workspace_view` is optional and additive, schema version unchanged, and enters the semantic hash only when
present. Event additions are optional fields and values under a new schema number; older schemas stay
readable and consumers ignoring unknown fields keep working. CLI envelope version stays 1 with an optional
`views` list. The desktop explains the resume refusal and offers the key in the node inspector.

## Validation

Temporary Git repositories with a fake adapter and explicit barriers: a Shell downstream of two isolated
writers sees both changes; conflicting writers give exit 4 at the second writer and the downstream node
never starts; chain A -> D -> N where D edits a line A changed builds without conflict; a defensive view
conflict is covered by a unit test on crafted commits; non-ancestor sibling excluded; determinism over 20
runs; a graph without the key has the same hash and, after normalising IDs and timestamps, the same
events and CLI output; `go test -race ./...` and `make check`. The ADR stays
`proposed` until the owner confirms it by merging.
