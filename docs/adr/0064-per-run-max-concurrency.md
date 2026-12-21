# ADR-0064 - Per-run max concurrency, lower-only

**Status:** accepted (owner decision-maker, 2026-12-03, #209 D1=A, D2=A)
**Date:** 2026-12-03
**Amends:** [ADR-0049](0049-new-run-with-preflight.md) decision 3, [ADR-0025](0025-capability-report.md) (additive within version 1), [ADR-0019](0019-local-run-store-and-loopback-api.md) (`POST /runs` gains an optional field, later slice)
**Feature:** F2.5e (`docs/features/F2.5e-new-run-preflight.md`), issue #209

**Amendment (2026-12-19, owner decision):** event schema 18 went to F3.5 `artifact_recorded`
(ADR-0074, #321). Slice B no longer reserves 18; it takes the next free event schema number when it
is implemented. Decision 4, Consequences, Implementation split and Validation below were edited to say so.

**Amendment (2026-12-20). Owner decision (2026-12-20, #360: D1 = A; D2 revised in chat to a
desktop-side bound of logical CPU cores).** Feature F2.5i
(`docs/features/F2.5i-settings-default-max-concurrency.md`).

- The desktop may set the engine's default: a Settings value kept by Electron main
  (`userData/execution.json`) is passed to the sidecar as `serve --max-concurrency N` when it starts,
  and a change applies through the F2.14 restart gate (ADR-0060 decision 6), never to a running engine.
- The engine is unchanged. `serve --max-concurrency` remains both the default and the limit
  (decision 1); there is no separate hard limit and none is added. The ticked D2 = A on #360 ("the
  engine's existing hard limit") assumed one; the owner replaced it in chat with the bound below.
- The desktop bounds what it passes: 1 to the number of logical CPU cores of the computer
  (`os.availableParallelism()`, falling back to `os.cpus().length`). Main validates the value; the
  renderer is not trusted. A saved value above this computer's bound is clamped to the bound for that
  session with a visible warning, and the saved file is kept unchanged (owner decision 2026-12-21;
  F2.5i requirements 4 and 11). With no saved value no flag is passed, so serve keeps its default 2,
  also on a one-core computer where 2 is above the bound (owner decision 2026-12-21).
- Per-run stays lower-only. The configured value becomes the flag, so it is the default and the
  limit that `GET /capabilities` reports and that `POST /runs` checks (422
  `max_concurrency_above_limit`); the New run stepper can only lower it for one run. "Raising above
  the flag" (Non-goals) stays out: the desktop raises the flag itself, not a request above it.
- No change to the request contract, the capability report, events or the run store.

## Context

The desktop New run screen shows "Max concurrency" as a disabled stepper (ADR-0049, decision 3):
the engine takes the value only from `serve --max-concurrency` (default 2), so a run cannot ask for
less. A person who wants one slow run to go node by node, or to be gentle on a rate-limited agent,
has to restart the engine.

Three facts shape the answer.

- The value is a bound on one run's scheduler (`runtime.Options.MaxConcurrency`). It is not a
  global cap across runs; two runs started together each get their own bound. Whether the engine
  needs a cross-run cap is an open question of F2.14 (open question 3) and stays there.
- The holder of the API token already has the authority to start any run, so a request that
  chooses a smaller bound grants nothing new. A request that chose a larger bound would override
  the limit the person set when they started the engine; that must not be possible.
- A run's durable state is exactly its event log (ADR-0027). A per-run setting that changes how
  the run executed belongs in that log, not in a file beside it.

## Decision

1. **Lower-only per-run value.** A later slice adds an optional `max_concurrency` to `POST /runs`.
   The ceiling is the engine's own `serve --max-concurrency`: it is both the default and the limit.
   There is no new flag. A request can only lower the value (1 to the flag), never raise it.
2. **Request contract.**
   - Absent or `null`: the default (the flag value).
   - Present and not an integer (string, float, bool, object): 400 `bad_request`.
   - Less than 1: 400 `bad_request`, "max_concurrency must be at least 1".
   - Greater than the limit: 422 `max_concurrency_above_limit`, "max_concurrency must be at most N
     (serve --max-concurrency)", with N the limit.
   - Check order: exactly one of `graph_path` and `graph_grant` first, then `max_concurrency`, then
     the grant lookup and `Start`. A bad value is refused before any grant is resolved or a run
     exists.
   - `StartFunc` takes a request struct `StartRequest{GraphPath, Inputs, MaxConcurrency}` instead of
     growing positional parameters. The response is unchanged: 202 `{run_id}`.
   - The desktop adds the key to its Electron main allowlist when the stepper is enabled; the
     renderer keeps no path to the sidecar that main does not forward.
3. **The renderer learns default and limit from `GET /capabilities`.** The report's `engine` gains
   `max_concurrency: {"default": N, "limit": N}`, additive within report version 1 (ADR-0025). Both
   fields are exposed although they are equal today, so either can change without a new contract.
   The field is absent, never zero, where there is no `serve` flag value. A client treats a missing
   field as unknown: the stepper stays disabled and shows "-".
4. **Recorded in `run_started`.** `run_started` gains an optional `max_concurrency`, written by both
   `run` and `serve`, under the next free event schema number when slice B is implemented
   (originally reserved as 18; 18 went to F3.5 `artifact_recorded`, see the amendment above). It is
   the effective value the run used. A log below that schema must not carry it, and when present it
   is at least 1. Older logs still decode; the UI shows "not recorded" for them. The number is taken
   in sequence after the schema changes already on main.
5. **Why not a side file or a settings route.** A side file would make a run's configuration live
   outside its log, contradicting ADR-0027. A settings route (the rejected D2 option) would add a
   second source of truth for a value the engine already owns and the capability report already
   carries.

## Interplay

- Shared-workspace Agent nodes stay serialized within a run (ADR-0015, conservative scheduling),
  whatever the value. Nodes that may run together, such as Shell nodes and worktree-isolated Agent
  nodes (ADR-0024), run up to the per-run value.
- ADR-0058 (redacted environment references) is unaffected; the value carries no secret.
- No change to graph files: the bound is a run option, not graph content, and does not enter the
  graph hash.

## Alternatives considered

### Keep it an engine flag and show it read-only (D1 = B)

Smallest change, and the stepper would still show the real value. Rejected by the owner's
decision-maker: it leaves "run this one gently" needing an engine restart.

### Let a request raise the value

Would make the flag only a default. Rejected: the flag is the limit the person chose for the
machine, and the API token holder should not be able to exceed it.

### Add a global cap across runs

A different problem (many runs at once), with its own design questions. Left to F2.14.

### A new settings route for default and limit (D2 = B)

Rejected, see decision 5.

## Consequences

- `engine.max_concurrency` is public contract from the first slice, before anything consumes it.
- The run-recording slice (slice B) takes the next free event schema number when it is implemented;
  it no longer reserves 18, which went to F3.5 `artifact_recorded` (amendment 2026-12-19).
- Per-run values can make one run slower than the engine default on purpose; that is visible in the
  log through `run_started.max_concurrency`.

## Compatibility and migration

Version 1 clients ignore the new `engine` field. Older desktops never send `max_concurrency`, so
the default applies. Existing logs are untouched.

## Non-goals

A global cap, raising above the flag, per-node concurrency, changing the value of a running run,
and changing the shared-workspace Agent serialization.

## Implementation split

- **Slice A (this change, #209):** this ADR and `engine.max_concurrency` in `GET /capabilities`
  (`internal/capability`, `cmd/agentplane/serve.go`). No event, schema, `POST /runs` or desktop
  change; the stepper stays disabled.
- **Slice B (later):** `POST /runs` field, `StartRequest`, the 400 and 422 responses and
  `run_started.max_concurrency` at the next free event schema number for `run` and `serve` (not 18,
  which went to F3.5 `artifact_recorded`).
- **Desktop slice (later):** the enabled stepper, the allowlist key and "not recorded" for older
  logs.

## Validation

Slice A: the report carries the configured value for the default 2 and a set 4, omits it when no
flag value exists, and the DTO is unchanged otherwise. Slice B adds the request-contract and
schema-gating tests for its event schema listed above.
