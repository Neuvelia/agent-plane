# ADR-0061 - executor_abandoned for every cancel cause (event schema 17)

**Status:** accepted (owner-delegated)
**Date:** 2026-12-03
**Features:** F3.4 (#190)
**Amends:** [ADR-0044](0044-event-schema-15-run-context.md) (`executor_abandoned`) and [ADR-0028](0028-cancel-timeout-reasons-and-process-ownership.md) (cancel reasons)

## Context

ADR-0044 bounds the wait for an executor that ignores a cancellation, but only
for the two timeout causes. An executor that ignores `interrupt` or
`user_cancel` still holds the scheduler forever: the run never reaches
`run_finished`. For the CLI a second signal or process exit ends the hang. A
long-lived process (the loopback API, the desktop) has no such exit, so a
`user_cancel` against a stuck executor would hang the run for good.

The bound is easy: `callBounded` abandons on any typed cause. The fact to record
is harder. `executor_abandoned.reason` is validated against the two timeout
reasons. Accepting `interrupt` under schema 15 would be wrong for readers:
`Event.UnmarshalJSON` runs `Validate()`, so a schema-15 reader that met reason
`interrupt` would fail with a payload error and make the whole run log
unreadable. ADR-0044 and the canonical spec (section 3) require an older reader
to report a newer log as "unsupported event schema version" instead. Gate check
kind `test_command` needed schema 15 for the same reason.

## Decision

1. An executor that ignores any typed run cancel cause (`interrupt`,
   `user_cancel`, `run_timeout`, `node_timeout`, `sibling_failed`) is abandoned
   after the abandon bound. A bare `context.Canceled` carries no typed cause, so
   it has no valid reason and keeps waiting for the executor.
   `sibling_failed` is accepted by the schema but is not currently emitted as an
   executor cause. `user_cancel` delivery from the API and desktop is pending
   (`serve.go` still uses a bare `stop()`, which keeps waiting); it arrives with
   F3.4b / task 2.
   Update (#190 task 2): `serve` now cancels with `interrupt` on shutdown and
   stdin close; API/desktop `user_cancel` stays pending (F3.4b).
2. Event schema 17 widens `executor_abandoned.reason` to every value of the
   closed cancel vocabulary. A reader rejects the three new reasons
   (`interrupt`, `user_cancel`, `sibling_failed`) on a record stamped below 17;
   `node_timeout` and `run_timeout` stay valid from 15. Unknown reasons are
   rejected at every schema.
3. Outcomes do not change: under a run cancel the node ends `cancelled` with the
   run reason (the abandonment is a diagnostic); under a node timeout it ends
   `failed`/`shutdown`. Event order stays `cancel_requested` <
   `executor_abandoned` < node terminal < `run_finished`.
4. Schema 16 belongs to the F2.3b change (#257). This change claims 17 through
   the constant `events.SchemaAbandonAnyCause`; if it merges first or #257
   renumbers, the change is that one constant.

## Alternatives rejected

- **Rely on escalation.** Escalate only shortens the proctree grace; it cannot
  unblock a Go executor that ignores its context, and `main.go` swallows a second
  signal today.
- **`os.Exit` on a second signal.** The run would have no `run_finished`.
- **Emit another existing event.** ADR-0044 rejected recording a false fact.
- **Abandon silently.** ADR-0044 rejects it: a stuck executor must not read as a
  clean cancel.
- **Keep timeouts only.** Leaves the hang; an API or desktop `user_cancel` in a
  long-lived server has no process exit to fall back on.
- **Widen the reasons without a schema bump.** Breaks older readers, as in
  Context.

## Compatibility

Additive. Logs of schemas 1-16 stay readable. Older readers fail on a schema-17
log that carries the new reasons with "unsupported event schema version". The
desktop decoder needs no change: it shows the reason verbatim.
