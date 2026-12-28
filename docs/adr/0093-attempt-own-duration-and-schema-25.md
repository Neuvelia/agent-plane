# ADR-0093 - An attempt records its own duration; event schema 25

**Status:** proposed
**Date:** 2026-12-28

## Context

`attempt_finished` is recorded by the coordinator after every node of a batch has returned, so the distance between
the `attempt_started` and `attempt_finished` timestamps includes the wait for the slowest peer. Since #527
`node_finished.duration_ms` is the node's own time, so a loop node could show 3 ms beside its only attempt's 3002 ms
(#534). Readers derived attempt time from those timestamps. The maintainer chose a recorded value (D1 = A) in chat
on 2026-12-28; the choice is to be confirmed in #534.

## Decision

1. `attempt_finished` gets an optional `duration_ms`, a non-negative integer. It is the attempt's own time: from its
   `attempt_started` timestamp until the worker that ran it returned, read from the run clock. It covers what that
   worker did: the producer (Agent or Shell), its change capture and workspace checks, the loop's check, and the
   closing workspace scan when this was the last attempt. It does not cover the check before attempt 1
   (`loop.baseline`), preparing an isolated worktree, waiting for batch peers, or accepting and integrating the
   result.
2. It is written for every outcome the running process measured: `accepted`, `rejected`, `needs_intervention`,
   `execution_error`, `cancelled` and `timeout`. For an abandoned executor (one that ignored its cancellation;
   after a node timeout its outcome is `execution_error`) it lasts until the scheduler stopped waiting.
3. An attempt that was recorded but that no worker ran (a resumable run lost its log) has `0`. An attempt never
   started has no events. An attempt left open by an earlier process and closed by `runs resume` has no
   `duration_ms`: how long it ran is not known.
4. An attempt is never longer than its node: it starts after `node_started` and both end at a worker's return.
5. Absent and `0` are different facts. A reader uses the field when present and otherwise the timestamp difference,
   and still gives no duration for an end recorded by a later process.
6. **Event schema 25** (`events.SchemaAttemptDuration`). The field is rejected in a log stamped below 25.

## Alternatives considered

### Record `attempt_finished` as soon as the attempt ends (#534 D1 = B)

Cons:

- Changes event order and lets workers reach the collector outside the coordinator's sorted order. Not chosen.

### Keep the timestamps and document it (#534 D1 = C)

Cons:

- Export, CSV and desktop keep showing numbers that contradict the node. Not chosen.

### Add the field without a schema bump

Cons:

- Payload decoding rejects unknown fields, so an older binary would report an invalid event instead of an
  unsupported schema (ADR-0027 decision 3).

## Consequences

### Positive

- Export JSON and CSV, `run` output, the run inspector, Attempt Compare and the timeline show the attempt's own time.

### Negative / trade-offs

- Event timestamps still show the moment of recording, so `attempt_finished.timestamp` can be later than start plus
  duration. The same holds for `node_finished` (#511).

## Compatibility and migration

Logs of schemas 1 to 24 stay readable and keep their old attempt durations. A binary that knows only schema 24
reports a schema 25 log as unsupported. No graph or export schema version changes: the export's `duration_ms` keeps
its name and type. The store gains the fixture `internal/store/testdata/schemas/v25.jsonl`.

## Validation

`internal/runtime/attempt_duration_test.go` (a hand-moved clock: a loop node finishes while a peer is still running),
`internal/domain/events/attemptduration_test.go`, `TestBuildAttemptDurationIsTheRecordedOne` and
`desktop/test/attempt-duration.test.ts`.
