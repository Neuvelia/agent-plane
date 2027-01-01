# ADR-0078 - Blast radius levels v0

**Status:** accepted
**Date:** 2026-12-18
**Amended by:** [ADR-0110](0110-codex-app-server-mode.md) (accepted 2027-01-01, not implemented): an Agent's question has level L3

## Context

ADR-0071 moved the consequence model out of F2.10 into the derived entry F3.9d
"Blast radius v0" (issue #187) and required its own spec and ADR before work.
Roadmap invariant "Human gates by blast radius, not model confidence"
(`canonical-spec.md` §8 item 6, AGENTS.md "Roadmap invariants") and owner decision
D14 (audit 2026-11-25, ADR-0036) fix the direction: a three-level model (L1-L3)
that decides how much human attention a change needs. Nothing defines the levels,
their inputs, where the level is computed or what it may drive.

Facts available today: the node type, the Agent `allowed_paths` intent, F3.1
isolation, F3.8 secret references and `environment_refs`, F1.8 `changed_files`
and scope check results, and the approval request a Human node emits
(`approval_requested`, event schema 9, ADR-0017). The F3.9 permission
declarations (spec `docs/features/F3.9-execution-policy-v0.md`, ADR-0029) are not
implemented yet.

Spec: `docs/features/F3.9d-blast-radius-v0.md`.

## Decision

The owner accepted all decisions below on 2026-12-18 (spec section "Owner
decisions").

1. **Three levels, decided by a table.** Source: architecture section 10.2.
   Rows are evaluated top-down per covered node; the first match wins. L3:
   an observed changed path outside the declared scope, observed changes with
   no declared scope, Shell `secret_env`, Agent `environment_refs`, and (from
   F3.9 declarations) network, secrets or paths outside the workspace. L2:
   observed in-scope changes in the shared workspace, and any missing fact
   (Shell producers, `test_command` Gates, no F3.9 data). L1: observed in-scope
   changes inside `isolation: worktree` (integrated only onto the run's
   `refs/agentplane/<run_id>/integrated` ref, never the source workspace;
   ADR-0024), an observed empty
   change list, Human and read-only Gate nodes. The declared scope is the
   `changed_files_scope` check's `allowed_paths` when one covered the attempt,
   otherwise the Agent's `allowed_paths`. Levels are ordered; the request level
   is the maximum over every transitive upstream node of the Human node that is
   not already behind an earlier Human node. It is computed per approval request
   only (no per-node live-map level in v0). Deliberate differences from section
   10.2: an out-of-scope but Git-reversible change is L3, not L2; "L1 auto-opens
   after checks" is not adopted (a level never skips a gate; F5.9).
2. **Inputs are deterministic facts only.** Node type, the declared scope,
   isolation, Shell `secret_env` (F3.8) and Agent `environment_refs` (F1.1,
   ADR-0058), F3.9 permission declarations, observed `changed_files` (only
   `provenance: observed`; provider-reported entries are ignored) and scope check
   results. Never a model's own assessment of risk, confidence or impact.
3. **The engine computes the level.** A pure function in `internal/domain`, called
   from the application layer when it builds the approval request, and recorded
   as part of the approval request context. The desktop renders it and never
   derives it (architecture rule R6). Recording it needs a new optional field on
   `approval_requested` (the payload has no free-form slot), an additive event
   schema bump to the next free schema number at implementation time (main is at
   schema 17; the number is not pinned here). The same optional object is carried
   by `run.ApprovalRequest` and `api.PendingApproval`, so `GET /approvals` serves
   the Inbox. The function returns only valid, bounded values (at most 8 reasons).
4. **Use in v0.** The level and the facts behind it are shown in the approval
   panel and the Inbox. A graph key under the F3.9 top-level `policy` mapping
   (for example `policy.human_gate_at`, no graph schema bump) may require a Human
   node downstream of every node whose static level is at or above L, checked by
   validation only. There is no runtime block and no automatic gating in v0
   (F5.9); a v0 Human gate approves a producer's result, not its side effects.
5. **Dependency and fail-closed.** F3.9d depends on F3.9's permission model for
   L3 inputs. Until that exists (T5), every Agent or Shell node is at least L2
   (`permission_unknown` applies only to them); L1 comes from Human and read-only
   Gate nodes, and for producers only once F3.9 data exists. Any input that is
   unknown or not recorded makes the level "at least L2", never L1, so
   uncertainty goes to a human.

### Amendment 2026-12-20 (owner decisions, T2)

- **Threshold and graph outputs: rule B.** Decision 4's validation requires,
  for every node at or above `policy.human_gate_at`, a Human node among its
  transitive dependents. A graph output whose value comes (transitively,
  through edges) from such a node is allowed only when the output's source node
  is, or transitively depends on, a Human node that transitively depends on the
  producer: the source waits for an approval that covers the producer. An output
  fed by the producer, or by a node that does not wait for the Human node, is
  refused with `E_POLICY_HUMAN_GATE_MISSING`, also when the Human node uses
  `on_reject: continue`. Graph input bindings are not edges and never count. The
  rejected alternative (no output reachable from the producer except through a
  Human node) made such a node unable to feed any output, since a Human node
  passes on only `decision`.
- **`W_POLICY_NOT_EVALUATED`.** A top-level `policy` holding only
  `human_gate_at` draws no warning, because validation applies that key in full.
  This interprets owner decision D1 of #330 (option A) for this key; any other
  key or node `config.policy` still warns until F3.9a T4.

### Amendment 2026-12-26 (all attempts of a node run)

The level of a node covers everything its node run's attempts changed that may
still be on disk, not only the last attempt. Keeping only the newest facts let a
later attempt remove what an earlier one recorded, so the request understated
what the approver was accepting.

- Observed changed files are the union over all attempts, together with the
  paths any `changed_files_scope` check found outside the scope.
- An attempt without `node_evidence`, or a scope check of any attempt that could
  not run, is a missing fact even when a later one is complete.
  `writes_in_scope` then gives way to `facts_missing` (both L2).
- A file a later attempt reverted stays listed. The level may overstate what is
  left on disk; it must not understate it.
- The approval context's changed-files list (ADR-0071) spans all attempts too;
  check and diff stay those of the last attempt.

No event or schema change. Implemented as recommended; owners may object in
review.

### Amendment 2026-12-28 (T5: permission inputs)

Implemented as recommended; owners may object in review.

- The permission rows read the `policy_evaluated` and `policy_violation` events
  of the covered node run, not the policy of the asking process.
- `permission_unknown` also covers a permission that is declared and not
  applied, and a missing `network` or `paths.write`. A limit that nothing holds
  says nothing about what the step did, so it cannot lead to L1. No producer
  reaches L1 today. Only an isolated Agent can, once F3.9b holds its network: a
  Shell node records no `node_evidence`, and a shared-workspace Agent never has
  `paths.write` applied.
- A recorded `out_of_scope_write` is `scope_violation` even for a path that
  `allowed_paths` allows; `scan_unobserved` of `paths_write` is a missing fact.
- A requested `paths_write` recorded `unenforceable` is a write limit that was
  not held, so it is `permission_declared`. Runs of a CLI before #494 and builds
  without the isolated Agent's integration check record it without any escaping
  root; the record cannot tell these apart, and they overstate to L3. No event
  or schema change.
- The omitted count of a violation is added to `omitted_reasons`.
- An approval already waiting keeps its recorded level after an upgrade.
- Node runs a resume abandoned only raise the level.
- Unchanged: validation, the static level (which does not read `network: on`),
  blocking, retries and approvals.

### Amendment 2026-12-31 (network: on in the threshold)

**Status of this amendment:** accepted by the owner on 2027-01-01
(#733, D1 = A).

The approval level read `network: on` as L3 and `policy.human_gate_at` did not,
so one node had two levels. One rule now serves both.

- What a node declares that alone makes it L3 is `secret_env`, an Agent's
  `environment_refs`, and `network: on`. One domain type
  (`blastradius.Declared`) holds this rule; the threshold check and the approval
  level both use it.
- `network: on` is the effective value: the node's `config.policy`, otherwise
  `policy.defaults`, in audit and enforce mode. Only Shell and Agent nodes have
  permissions.
- An absent `network` adds nothing to the static level. The approval level reads
  it as unknown (L2), which is also the static level of an Agent or Shell node.
- A graph with `human_gate_at: L3` and such a node that no Human node covers as
  rule B requires fails validation with `E_POLICY_HUMAN_GATE_MISSING`. This is a
  behaviour change. The graph hash and the event schema do not change.
- A stored run of such a graph is not resumed: the resume refuses the graph kept
  with the run, names the node and asks for a new run, as for any graph this
  program no longer accepts. `runs show` reads it as before.
- This includes a run waiting for approval: it can no longer be decided with
  this version, and its finished work is not carried over to the new run. Finish
  such runs before the upgrade, or with the earlier version.
- The line of amendment 2026-12-28 that a waiting approval keeps its recorded
  level holds only for runs whose graph is still accepted. Its line that the
  static level does not read `network: on` is replaced by this amendment.

## Alternatives considered

### Compute the level in the desktop

Pros:

- Quick to show.

Cons:

- Rejected by ADR-0071: a classification that drives a human decision would be a
  business rule in the renderer (R6).

### Level reported by the model

Pros:

- Trivial to obtain and sensitive to context.

Cons:

- Rejected by the invariant "human gates by blast radius, not model confidence"
  and the invariant "evidence before confidence": a self-assessment is not a
  fact and can be wrong or manipulated.

### Five levels (or a numeric score)

Pros:

- Finer grading.

Cons:

- D14 names L1-L3; more levels need thresholds and calibration that no input
  supports today. Can be added later without changing the ordering.

### Wait for the full F3.9 permission model

Pros:

- L3 inputs exact from the start.

Cons:

- Blocks the useful L1/L2 slice indefinitely (F3.9 is `not_started`); the
  fail-closed rule in decision 5 makes the partial model safe.

## Consequences

### Positive

- The approver sees a consistent, explainable level built from recorded facts.
- Policy can require a human at or above a level without a policy language.
- The model has an owner, and R6 and the blast-radius invariant hold.

### Negative / trade-offs

- Agent `environment_refs` make the level L3, and provider keys travel through
  them for most adapters (for example Gemini, Cursor, Copilot), so most such
  agents read L3. This fails closed and is kept deliberately.
- Without F3.9 data most runs read "at least L2"; the level is coarse until F3.9
  lands.
- A possible event schema bump touches every consumer of `approval_requested`.

## Compatibility and migration

Documentation only in this change. At implementation time the field is optional
and additive: streams recorded before it show "not computed", never a guessed
level. The threshold key lives under F3.9's optional top-level `policy` mapping,
so the graph schema version is unchanged (decision 4); a graph without the key
hashes as before. An engine without F3.9d rejects the key as an unknown field.

## Validation

- Table-driven tests of the pure function for every input combination, including
  unknown inputs.
- A test that a model-supplied value cannot change the level.
- The desktop shows the recorded level without computing it (a test that renders
  a fixture with a level the desktop could not derive).
- Replay test: an approval request without the field renders as "not computed".
