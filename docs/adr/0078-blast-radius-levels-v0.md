# ADR-0078 - Blast radius levels v0

**Status:** proposed
**Date:** 2026-12-17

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

1. **Three levels.**
   - L1: read-only, or writes confined to the declared scope, and reversible.
   - L2: writes in the workspace within the declared scope, reversible through Git.
   - L3: anything outside the declared scope, network use, secrets, or
     irreversible side effects.
   The levels are ordered (L1 < L2 < L3) and the level of a request is the
   maximum over the nodes it covers. The set is closed in v0.
2. **Inputs are deterministic facts only.** Node type, the declared write scope,
   isolation, secret references and environment references, F3.9 permission
   declarations, observed `changed_files` and scope check results. Never a model's
   own assessment of risk, confidence or impact.
3. **The engine computes the level.** A pure function in `internal/domain`, called
   from the application layer when it builds the approval request, and recorded
   as part of the approval request context. The desktop renders it and never
   derives it (architecture rule R6). Recording it may need a new field on
   `approval_requested`, which is an additive event schema bump to the next free
   schema number at implementation time (17 is held by open PR #285; no number is
   pinned here).
4. **Use in v0.** The level and the facts behind it are shown in the approval
   panel and the Inbox. A graph-level policy may require a human gate at or above
   a level. Automatic gating rules beyond "require approval at or above L" are out
   of v0.
5. **Dependency and fail-closed.** F3.9d depends on F3.9's permission model for
   L3 inputs. Until that exists, v0 computes L1 and L2 from facts available today;
   any input that is unknown or not recorded makes the level "at least L2", never
   L1, so uncertainty goes to a human.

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

- Without F3.9 data most runs read "at least L2"; the level is coarse until F3.9
  lands.
- A possible event schema bump touches every consumer of `approval_requested`.

## Compatibility and migration

Documentation only in this change. At implementation time the field is optional
and additive: streams recorded before it show "not computed", never a guessed
level, and the graph schema is unchanged unless the graph-level threshold needs
a key (decided in the spec's task split).

## Validation

- Table-driven tests of the pure function for every input combination, including
  unknown inputs.
- A test that a model-supplied value cannot change the level.
- The desktop shows the recorded level without computing it (a test that renders
  a fixture with a level the desktop could not derive).
- Replay test: an approval request without the field renders as "not computed".
