# ADR-0077 - Downstream view of integrated units

**Status:** proposed
**Date:** 2026-12-17
**Feature:** F3.1b (`docs/features/F3.1b-downstream-file-visibility.md`)

## Context

ADR-0024 integrates accepted isolated Agent units onto `refs/agentplane/<run_id>/integrated`
and never touches the user's branch, index or working tree. Its decision 4 starts every isolated
node from the run base, and decision 5 leaves Gate, Shell and Human nodes in the source
checkout. The result is that no downstream node, isolated or not, can read the files its
isolated upstream produced. A "workers, then run the tests" pipeline cannot be built in one run.
ADR-0024 defers the fix to F3.1b (`base = run base + accepted upstream units`), and ADR-0041
alternative C names the same need.

This decision changes workspace isolation, event semantics and which parts of the user's
repository the runtime writes to (refs and worktree metadata only). Those are `AGENTS.md` ADR
triggers. F3.1c (#189) is stopped because Shell loop producers cannot be enrolled in `units`
(ADR-0015 / F1.7 `validateUnits` accepts Agent only); this ADR does not depend on it and changes
no unit enrollment.

## Decision

1. **Base of a downstream node.** The base is the run base commit plus the accepted and
   integrated isolated units the node depends on through edges, transitively, merged in the
   ADR-0024 acceptance order restricted to that set. The result is a *view commit* stored at
   `refs/agentplane/<run_id>/views/<ref-safe node>`; the integrated ref does not move. Edges are
   data dependencies (AGENTS.md rule 4), so unrelated isolated siblings are not visible.
2. **Who gets the view, opt-in.** (a) An isolated Agent starts its worktree from the view commit;
   at acceptance its unit commit's parent and the integration merge base are the view commit so a
   sequential edit of a file an upstream unit also changed does not conflict. (b) A standalone
   Gate or Shell node gets an ephemeral worktree at the view commit for its execution, removed
   afterwards, read-only by convention. Both are selected by `config.workspace_view: integrated`;
   absent means today's behaviour. Opt-in keeps existing graphs unchanged because the graph is the
   contract. Whether the opt-in form is right is an open owner question (`needs_decision`
   F3.1b-Q1); this ADR stays `proposed` until it is answered.
3. **Conflicts.** If the upstream units cannot be merged for a view, the downstream node does not
   start and the run ends `needs_intervention` with sorted, bounded paths: one conflict model,
   shared with ADR-0024.
4. **Events.** Reuse the ADR-0024 isolation events. New optional fields are needed (view commit,
   upstream units, a view marker on prepared, conflict and released facts). They are additive
   under the next free event schema number at implementation time (17 is held by open PR #285);
   this ADR pins none.
5. **Platform and limits.** Linux and macOS only, like F3.1. A view is not a sandbox: writes into
   it are discarded and never integrated, and confinement stays with F3.9.

## Alternatives considered

### Alternative A: merge accepted units to the user's branch

Pros:

- Downstream nodes read the real checkout; no extra worktree.

Cons:

- Mutates the user's tree and conflicts with uncommitted edits; hard to reverse; a conflict
  mid-run leaves a half-applied tree. This is ADR-0024 alternative C, rejected for the same
  reasons.

### Alternative B: give downstream nodes only the integration ref path

Pros:

- Smallest runtime change; the node does its own `git checkout`.

Cons:

- Moves the isolation work onto every graph author and every command, runs Git (with hooks and
  filters) in an environment the runtime does not control, and makes the per-node view depend on
  the global tip instead of the node's dependencies.

### Alternative C: automatic view for all downstream nodes

Pros:

- No new graph key; "just works".

Cons:

- Silently changes which files existing graphs read and so their output; breaks the rule that
  the graph is the contract and that a graph without a new key is byte-identical. Possible later
  as a default flip with its own migration decision.

## Consequences

### Positive

- "Workers then verify" pipelines work inside one run, with deterministic, conflict-explicit
  views and the user's tree untouched.
- Reuses ADR-0024 mechanisms (`merge-tree`, refs, controlled Git, retention).
- Existing graphs, hashes and event streams are unchanged.

### Negative / trade-offs

- More refs under `refs/agentplane/<run_id>/views/` and more worktrees; disk grows with
  consumers.
- An extra merge step before a node starts, and a new failure point before downstream execution.
- Read-only is a convention only; a Shell command can write into the view and the write is
  silently discarded.
- Integration needs an explicit merge-base argument.

## Compatibility and migration

`workspace_view` is optional and additive, schema version unchanged, and enters the semantic hash
only when present. Event additions are optional fields and values under a new schema number;
older schemas stay readable and consumers ignoring unknown fields keep working. CLI envelope
version stays 1 with an optional `views` list. The desktop needs no change.

## Validation

Temporary Git repositories with a fake adapter and explicit barriers: a Gate downstream of two
isolated writers sees both changes; same-file conflict gives exit 4; sequential same-file edit by
a downstream isolated Agent integrates cleanly; non-ancestor sibling excluded; retry sees the same
view; determinism over 20 runs; a graph without the key is byte-identical; `go test -race ./...`
and `make check`.
