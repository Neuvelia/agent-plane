# ADR-0071 - F2.10 completion: attempt diff in the approval panel, blast radius moved to F3.9d

**Status:** accepted
**Date:** 2026-11-29

## Context

F2.10 (Human Gate UI) stayed `partial` for one unchecked criterion of its spec:
"blast radius in the panel (F3.9) and a diff body in the panel (attempt diff panel,
ADR-0026)" (issue #187).

- **Diff body.** The engine records bounded, redacted per-attempt diffs as
  `attempt_diff` events behind `--record-diffs` (event schema 12, ADR-0026). The
  desktop did not read them, and its "Record file diffs" setting was drawn as
  "Soon" (F2.5f), so a desktop-started run could never carry a diff.
- **Blast radius.** Owner decision D14 (audit 2026-11-25) and
  `canonical-spec.md` §6 put the consequence model (L1–L3) into F3.9. The F3.9
  spec lists "blast-radius levels and human approval by consequence" as a
  non-goal ("separate feature") and points policy-driven approval to F5.9/F6.4.
  The model therefore had no owner, no definition and no inputs, and F2.10 could
  not be finished. A level computed in the renderer would also be a business rule
  in the UI (architecture rule R6), so the panel cannot simply invent one.

The owner decided on 2026-11-29: show the recorded diff in the approval panel now
(with the desktop switch), and move blast radius out of F2.10 by ADR.

## Decision

1. **Diff in the approval panel (F2.10 FR9, new criterion F2.10-AC3).** For each
   direct dependency of a waiting human node, the node panel and the Inbox
   approval detail show the recorded `attempt_diff` of the same last attempt
   whose check and changed files they already show: per file the path, change
   kind, line counts and, on demand, the patch as plain text; a file without a
   patch says why (closed `omitted_reason` vocabulary); a summary diagnostic or a
   missing summary is said, never hidden. No diff means "not recorded", never an
   empty diff. It is a pure view of existing events: no new event, route or
   schema, and no decision logic.
2. **Desktop switch.** Settings → Recording gets a working "Record file diffs"
   switch, separate from "Record run values" (ADR-0026 D3), off by default. It
   starts `agentplane serve` with `--record-diffs` on the next app start. It
   shares the list of environment variables to hide with run values; while a
   listed variable is unset, neither kind of recording is enabled (the existing
   ADR-0023 rule). The preference file stays version 1; a file without `diffs`
   reads as off.
3. **Blast radius leaves F2.10.** The consequence model (levels, inputs,
   thresholds, and any approval driven by it) becomes the derived entry
   **F3.9d "Blast radius v0"** under F3.9, `not_started`, which needs its own spec
   and ADR before work. It reconciles D14 (the model belongs with execution
   policy) with the F3.9 spec (not part of the v0 permission enforcement). F2.10
   no longer depends on it and is `done` once criterion AC3 is met.
4. **Out of F2.10:** the Attempt Compare diff panel (F2.8 FR17) stays with F2.8b.

## Alternatives considered

### Keep blast radius in F2.10 and wait for F3.9

Pros:

- No change to the roadmap structure.

Cons:

- F2.10 stays `partial` with no date: F3.9's own spec excludes the model, so
  nothing would ever deliver it.

### Compute a blast-radius level in the desktop now

Pros:

- Visible quickly.

Cons:

- A classification that drives a human decision would live in the renderer
  (R6), without a spec, inputs or thresholds; it would have to be replaced.

### Drop blast radius from the roadmap

Pros:

- Simplest.

Cons:

- Contradicts roadmap invariant 6 ("human gate by blast radius") and D14.

## Consequences

### Positive

- The person approving sees what the gated Agent attempt actually changed.
- F2.10 is complete and the blast-radius work has an explicit owner entry.

### Negative / trade-offs

- With the switch on, file contents of Agent attempts are written into the local
  run history; only listed environment variables are masked (ADR-0026 Q4). The
  switch states this next to it and in its accessible description.
- Diffs exist only for loop Agent producers (ADR-0026 D6); Shell and non-loop
  nodes show "not recorded".

## Compatibility and migration

No change to events, the event schema, the loopback API, the graph schema or the
CLI. Streams of schemas 1–11 and streams recorded without `--record-diffs` show
"not recorded". The desktop recording preference gains an optional `diffs` field;
older files read as off.

## Validation

- `desktop/test/approval-diff.test.tsx` (`[F2.10-AC3]`) on an engine-recorded
  fixture (`desktop/test/fixtures/agent-diff-approval.json`, kept current by
  `internal/runtime/desktop_diff_fixture_test.go`).
- `desktop/test/recording.test.tsx` and `desktop/test/settings.test.tsx`
  (`[F2.10-AC3]`) for the switch and the serve flags.
- Stories `InspectorWaitingForHumanDiff` and `InboxApprovalWithDiff` assert the
  rendered diff in the story smoke.

## Amendment 2026-12-26 (changed files span all attempts)

In decision 1 the recorded diff stays that of the last attempt, but the changed
files beside it are those of every attempt of the node (ADR-0078 amendment
2026-12-26). Implemented as recommended; owners may object in review.
