# ADR-0067 - Baseline and golden preflight for loop checks

**Status:** accepted
**Date:** 2026-11-27
**Accepted:** by the owner on 2026-12-21 (PR #208), together with the F1.4c spec decisions: a green
baseline stays a failure in v1 (alternative B rejected); exit 126/127 inside the loop becomes `check_broken`
only through a follow-up amendment of ADR-0042 (alternative C), not in F1.4c.
**Amendment (2026-12-22, implementation of the baseline part; revised in review 2026-12-23):** clarifies what
decisions 1, 2, 3 and 6 left unstated, see "Amendment 2026-12-22" below. These are implementation
clarifications, not owner decisions, and none contradicts an accepted decision. An earlier draft of item 6 did
(it made files left by the baseline a failure); it was withdrawn.
**Amendment (2026-12-29, implementation of decision 4):** the golden proof, see "Amendment 2026-12-29" below;
again implementation clarifications, not owner decisions.
**Amendment (2026-12-30, implementation of the golden part of decision 6):** see "Amendment 2026-12-30" below;
an implementation clarification like the others, not an owner decision.
**Feature:** F1.4c (issue #204)
**Extends:** ADR-0042 (test_command), ADR-0014 (loop); relies on ADR-0015 (acceptance only from a producer)

## Context

A `test_command` loop check (ADR-0042) only proves something if it is red
before the change and green after a correct change. Nothing verifies either
property today, so a loop can burn its whole attempt budget on a check that
was already green, broken (exit 126/127) or unable to recognize a correct
change.

The reference project in the adoption analysis
(`kacwojdev/agent-control-plane`) stops such units with zero model calls,
using four named reasons. It measured that naming the causes made most of its
wasted runs explainable.

## Decision

1. **Opt-in.** `loop.baseline: {require: red, golden_patch?: ABS_PATH}`, valid
   only for a `test_command` Gate. Without it nothing changes.
2. **Baseline run.** Before attempt 1, the Gate runs once with the producer's
   ordinary inputs and no candidate outputs. A Gate that cannot be evaluated
   without a candidate output is a validation error, not a silent skip.
3. **Classification.** The baseline is not an attempt and does not consume
   `max_attempts`.
   - Exit 126/127 or a start failure → `check_broken`.
   - Exit 0 → `baseline_green`.
   - Any other non-zero exit → red, and the loop proceeds.
4. **Golden proof.** With a red baseline and `golden_patch`, the patch is
   applied with `git apply` in a temporary linked worktree at `HEAD` (F3.1
   machinery) and the Gate runs there. A patch that does not apply gives
   `golden_broken`. A Gate that is not green gives `check_unproven`. The
   worktree is always removed, and the source checkout and index are never
   touched.
5. **All four outcomes are failures**, not successes: node `failed` with that
   `failure_kind`, run exit 4, and zero producer starts. A green baseline does
   **not** publish accepted outputs, because acceptance comes only from a
   producer attempt and a green Gate (ADR-0015).
6. **Event.** A new `baseline_check` event carries the baseline Check Result,
   the golden Check Result if any, and the classification (additive schema
   bump).

## Amendment 2026-12-22 - clarifications from the baseline implementation

Where the decisions were silent, the fail-closed answer was taken; item 6 follows what
FR6 already accepted.

1. **Input binding.** `test_command` requires `input`, and a loop requires a
   candidate binding (F1.4b, F1.6). A Gate with a baseline therefore binds `input`
   from `node.inputs.PORT` and the candidate to a second Gate input without
   `required`. `docs/graph-spec.md` has the example. A required Gate input bound to
   a candidate output is `E_BASELINE_NEEDS_CANDIDATE`.
2. **Event.** `baseline_check` is event schema 23. Payload: `classification`
   (`red`, `baseline_green`, `check_broken`), `check` and `exit_code` (both absent
   only when the check could not start) and `reason` (present exactly when the
   classification stops the node). It names the node run and has no attempt ID. A
   golden result has no field yet: it needs its own schema bump.
3. **Start failure** includes a missing or non-directory `cwd`. The reason is one of two
   fixed texts, one for the working directory and one for the command, each with the
   hint. Neither it nor the run failure shows a path or an OS error. For exit 126/127
   the quoted last stderr line comes from redacted evidence, is at most 256 bytes and
   is left out when stderr was cut, because evidence keeps the start of the stream.
4. **Order.** The baseline is a round of its own in the node's batch: attempt 1
   starts after that round. A sibling failure in it cancels the node before attempt
   1, as it cancels a retry. The secret scan window of the node run opens before the
   baseline.
5. **Deadlines.** `timeout_seconds` bounds one producer attempt and does not apply.
   The bound of `test_command` does (10 minutes). Its timeout, a signal and an
   unusable observation are `executor` failures without a `baseline_check`. The
   node's `node_finished` then carries `E_BASELINE_CHECK_TIMEOUT`,
   `E_BASELINE_CHECK_SIGNAL` or `E_BASELINE_CHECK_ERROR`, so the trace says why. The run
   deadline cancels the node.
6. **Files the baseline leaves** stay, in a shared workspace and in an isolated
   worktree alike, as spec FR6 accepts and as the loop's own check already may. They
   are part of the state before attempt 1: that attempt's diff and Git evidence do not
   claim them. Under `isolation: worktree` the integrated unit is the whole
   worktree, so files that Git does not ignore are delivered with the unit; files
   that are ignored at integration time, after any `.gitignore` edit by the producer,
   are not.
7. **Golden patch.** Until decision 4 is implemented, `golden_patch` is refused by
   validation with `E_BASELINE_GOLDEN_UNSUPPORTED`. It is never ignored. (Superseded by the
   amendment of 2026-12-29.)

## Amendment 2026-12-29 - clarifications from the golden proof

1. **Commit.** "At `HEAD`" is `HEAD` when preflight runs, or the base commit of the run for a node
   with `isolation: worktree`. Uncommitted changes of the source are accepted, unlike for isolation
   (ADR-0024): the proof is about the commit, and refusing them would also refuse a resume after a
   node that wrote into the shared checkout.
2. **Refusals.** Submodules, filter drivers, a check directory outside the commit and systems other than
   Linux and macOS fail preflight, because a checkout would be incomplete or run commands. Merge drivers
   do not: nothing is merged.
3. **Not green** includes exit 126 and 127 and a start failure: all are `check_unproven`. A patch file that
   is missing, unreadable or not a regular file is `golden_broken`, like one that does not apply. The
   repository's `apply.*` configuration is overridden.
4. **Operational errors** use the baseline's codes. A patch that turns the directory of the check into a
   link is `E_WORKSPACE_REPLACED`.
5. **Cleanup** runs detached from cancellation, bounded by the worktree cleanup timeout. A failure changes no
   outcome, as in ADR-0024, and is reported in the run result.
6. **Event (settled on 2026-12-30).** Decision 6 and item 2 above ask for a golden Check Result in `baseline_check` with its
   own schema bump. It is not implemented: the trace shows a red `baseline_check` and the failure kind on
   `node_finished`. The number and the shape of the field need a decision (#204). (Settled by the amendment of
   2026-12-30.)

## Amendment 2026-12-30 - the golden Check Result in `baseline_check`

Item 6 above left the schema number and the field shape open. The smallest additive shape that satisfies
decision 6 was chosen.

1. **One event.** Decision 6 names one `baseline_check` that carries the baseline Check Result, the golden
   Check Result if any, and the classification, so no second event type or second `baseline_check` is added.
   The coordinator already appends it when the worker that ran both the baseline and the proof returns, which
   is before the node's next or terminal event. The red baseline therefore stays in the trace when the proof
   is cancelled or ends in an operational error. A runner process that dies during the proof records neither,
   as it records none for a crash during the baseline: the node has no attempt, and a later run of it runs
   both again.
2. **Schema 28.** An optional `golden` object: `classification` (`green`, `check_unproven`, `golden_broken`),
   and `exit_code`, `check` (the version-1 Check Result) and `reason` as in the baseline. The outer
   `classification` and `reason` keep describing the baseline. `golden` is allowed only with `red`. `green`
   has a check with exit 0 and no reason. `check_unproven` has a reason and a check with a non-zero exit, or
   no check when it could not start. `golden_broken` has a reason and no check. A reader rejects `golden`
   below schema 28; schema 23 to 27 logs stay readable.
3. **No answer, no `golden`.** A timeout, a signal, a cancellation, a refused command, a replaced check
   directory, a worktree that could not be created and a Git that could not run leave `golden` absent; the
   node's `node_finished` (or the policy events) says why.
4. **Content.** The Check Result is redacted and bounded as the baseline's is. The `golden_broken` reason is
   `golden patch: ` and a fixed text that says why; the path of the patch stays in the run result only, and
   the runner adds no patch content or OS error. The check runs on the patched files, so its own output, and
   with it the evidence and the reason, may quote them, as the baseline's may quote the workspace.
5. Execution, classifications, failure kinds and exit codes are unchanged, and a loop without
   `golden_patch` records the same payload as before.

## Alternatives considered

### A. Always run a baseline

Pros:

- Catches bad checks everywhere.

Cons:

- Changes every existing loop.
- Doubles the check cost.
- Is wrong for checks whose input exists only after the producer runs.

### B. Green baseline = success ("already satisfied")

Pros:

- Re-running a graph on already-fixed repositories becomes free and green,
  which the reference project relies on for batch changes.

Cons:

- Publishes no producer output, or would have to invent one. Downstream nodes
  bound to producer outputs cannot run.
- Contradicts ADR-0015.

Can be revisited with a dedicated "satisfied" outcome and an explicit graph
rule for dependents.

### C. Treat exit 126/127 as `check_broken` everywhere, not only at baseline

Pros:

- Also catches a check broken by the change itself.

Cons:

- Amends ADR-0042 semantics inside the loop.

Accepted by the owner (2026-12-21) as a follow-up amendment to ADR-0042,
kept out of this decision so that F1.4c stays additive. That amendment is in ADR-0042
(2026-12-30, F1.4b).

## Consequences

### Positive

- Zero-token stops with typed, countable reasons.
- The golden proof turns "the check tests the change" from an assumption into
  evidence.

### Negative / trade-offs

- An extra check run per node, and a worktree per golden proof.
- A `workspace_writes` check may change the workspace before attempt 1. That is
  documented, not prevented (use F3.1 isolation or F3.9f confinement).

## Compatibility and migration

Additive. Graphs without `loop.baseline` are unchanged in hash and behavior.

## Validation

F1.4c acceptance criteria. After adoption, a count of the four failure kinds
across real runs shows how many attempts were saved.
