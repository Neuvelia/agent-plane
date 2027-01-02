# ADR-0041 - Workspace isolation for Shell nodes

**Status:** accepted (owner, 2026-12-22, #189 D1 = A: extend ADR-0024 to loop Shell units, option B below); amended 2026-12-22 (replaced directories, #425);
also on Windows since #701 (ADR-0082 W-T4; owner, 2027-01-01, D1 = A)
**Date:** 2026-11-26
**Feature:** F3.1c (`docs/features/F3.1c-shell-workspace-isolation.md`); extends ADR-0024 (Agent scope) and amends ADR-0015 (`units` accepts loop Shell nodes)
**Closes:** issue #189 (owner decision Q17: a gap until an ADR decides; decided by D1 = A)

## Context

Roadmap F3.1 scope is a worktree or isolated checkout per node or unit so parallel units and retries do not
overwrite each other. Implemented: `isolation: worktree` is opt-in and applies only to loop-enabled Agent nodes
listed in `units` (`internal/runtime/isolation.go`, `isolatedNodes`). Shell, Gate and Human nodes are not
isolated. ADR-0024 decision 5 and F3.1 Q4 defer Shell isolation to a follow-up without an ID.

Facts:

- A Shell node's `cwd` is a config string, absolute or relative to the runner's working directory
  (`graph-spec.md`); it is not derived from a `workspace` field like Agent.
- Shell loops (F1.6a, ADR-0018) produce attempts that write into the shared checkout, the same hazard F3.1 solved
  for Agents: a parallel sibling or a retry can overwrite files.
- ADR-0024 integration is triggered by the F1.7 accept-once transition over `units`; Shell loop producers with
  Return Envelopes are enrolled in the same mechanism (ADR-0018), to be confirmed in implementation.
- A worktree is not a sandbox (F3.9 owns confinement); a command with an absolute path still writes outside.
- Gate nodes read files at a path; a standalone Gate observes the source checkout and so does not see integrated
  results (ADR-0024 decision 5). That downstream visibility problem is F3.1b, not this ADR.

## Decision

Option **B**: allow `config.isolation: worktree` on **loop-enabled Shell producer nodes listed in
`units`**, reusing the ADR-0024 mechanism unchanged (per-node linked worktree, deliver as refs, serial
deterministic integration, conflict means `needs_intervention`). Standalone Shell, Gate and Human nodes remain
unisolated. Downstream visibility of integrated files stays F3.1b.

1. Same constraints as Agent: base SHA at run start, dirty-source preflight refusal, untracked files not carried,
   unknown filter drivers rejected, controlled Git invocation, hooks never run.
2. **cwd mapping.** For an isolated Shell node, `cwd` must resolve inside the source repository root. The runtime
   remaps it to the same repository-relative path inside the node's worktree. A `cwd` outside the repository, or a
   non-existent mapped directory, fails preflight before `run_started`. Relative `cwd` is resolved against the
   source root first, then remapped.
3. The embedded Gate of an isolated Shell loop evaluates that node's worktree, as for Agent.
4. `command` and `args` are not rewritten. An absolute path in `args` is a documented escape (worktree is not a
   permission boundary); F3.9 `paths.write` with `isolation: worktree` is the confinement route and F3.9's
   isolation requirement already names isolation as the contained mode.
   The dependency on `units` needs an enrollment change: before this ADR `units` accepted only loop Agent nodes
   (ADR-0015). It now accepts loop Shell nodes as well, with or without isolation, under the unchanged F1.7 rules.
5. Isolation on any other Shell shape fails preflight with a message naming the node and the requirement.

### Clarifications recorded at implementation

The text above left these points open; each takes the narrower reading and can be relaxed later.

- **Which repository.** A Shell names no `workspace`. An absolute `cwd` selects the Git worktree that contains it. A
  relative or absent `cwd` selects the one that contains the runner's working directory, and the path is then
  resolved against that repository's root, not against the runner's directory. All isolated nodes of a run, Agent and
  Shell, must still resolve to one repository.
- **Missing mapped directory.** The directory must be part of the base commit. Symlinks are resolved in the source
  first, so a tracked symlink that names the source checkout by absolute path maps to its real place in the worktree
  instead of leading back to the source.
- **Embedded Gate.** A Gate `workspace` or `cwd` of an isolated Shell loop follows the same rule.
- **Replaced directory (amendment, #425 D1 = A).** A Shell attempt or a Gate command can replace the mapped `cwd`, a
  parent or the worktree root with a symlink to the source, where the next attempt would run. Every mapped directory is
  therefore checked before each attempt, before the Gate and before the snapshot; a replacement is an operational error
  that names the node and the key and is not retried. Details and limits: ADR-0024, amendment of the same date.
- **Secret scan.** A Shell with `secret_env` is scanned (F3.8) over its whole worktree, not only its `cwd`: every
  file Git does not ignore is integrated, wherever it is. Ignored files are scanned too, although they are not
  integrated and are deleted with the worktree under the default retention.
- **Events.** The isolation events do not carry the node type and gain no field; it is read from the graph. The Return
  Envelope of a Shell unit has an empty `intended_scope`: a Shell declares none.

## Alternatives considered

### A. Keep Shell unisolated and document

Pros: no work; Shell commands are deterministic and author-controlled, hazard limited to parallel siblings that
write the same file.

Cons: roadmap F3.1 wording unmet; correction loops over Shell still overwrite the shared tree; F3.9 `paths.write`
for Shell would have no contained mode.

### B. Isolate loop-enabled Shell producers in `units` (chosen)

Pros: reuses the proven mechanism and event shapes; smallest change; closes the retry/parallel hazard for the
nodes that actually write files; `cwd` mapping is explicit and testable.

Cons: `cwd` remapping is a new rule to explain; standalone Shell nodes (for example a test runner after workers)
are still not isolated and still cannot see integrated files (F3.1b); some events need the node type widened.

### C. Isolate every Shell node, including standalone ones, with an ephemeral worktree at the integrated tip

Pros: gives "workers then test" pipelines the integrated result.

Cons: that is F3.1b semantics (base = base + accepted upstream) with its merge-before-start and conflict paths;
mixes two decisions; much larger consequence analysis. Better as a separate decision.

### D. Process or container sandboxing for Shell

Out of scope: F3.9 and later.

## Consequences

### Positive

- Shell producers get the same no-race, no-leak-of-rejected-attempts guarantees as Agents.
- A named target (F3.1c) replaces the unnamed deferral in F3.1 and ADR-0024.

### Negative / trade-offs

- Windows: F3.1c follows the platform rules of F3.1. ADR-0082 (accepted 2026-12-22,
  supersedes the earlier wording here) decides them, and loop Shell units run there since #701. `runs resume`,
  `runs worktrees` and golden patches do not; the F3.1 spec, "Windows", lists the limits.
- Users must understand two caveats: not a sandbox, and standalone consumers do not see integrated files.

## Compatibility and migration

Additive: `isolation` already exists in the Agent field registry; allowing it for Shell adds a registry entry and
a validation rule. No schema bump (`config` is an open per-type mapping; confirm with graph owner), no new event
types if the existing isolation events carry the node type. If an event field must be added, it takes the next
event schema number owned by the schema-numbering owner (issue #84 wave), not chosen here. Existing graphs are
unaffected: absent `isolation` means `none`.

## Validation

F3.1c acceptance criteria: two parallel isolated Shell producers write the same file without a race, a rejected
Shell attempt never reaches the integrated ref, `cwd` remap and escape failures are tested. Evidence per criterion is
in `docs/roadmap/features.yaml` (F3.1c).
