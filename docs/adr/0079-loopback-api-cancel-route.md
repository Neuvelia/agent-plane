# ADR-0079 - Loopback API cancel route

**Status:** accepted
**Date:** 2026-12-20
**Features:** F3.4 (#334, #190): the API/desktop `user_cancel` and criterion D6 ("a cancel arriving over the
loopback API is persisted before it is acted on"); F2.14 (#283): AC5 and AC8
**Builds on:** [ADR-0028](0028-cancel-timeout-reasons-and-process-ownership.md) (accepted 2026-12-20, #334 D2),
[ADR-0019](0019-local-run-store-and-loopback-api.md) (loopback API), [ADR-0027](0027-durable-run-state.md)
(durable run state), [ADR-0011](0011-bounded-normalized-progress.md) (cancel facts are outside the progress retention),
[ADR-0059](0059-process-liveness-judged-per-thread.md), [ADR-0061](0061-executor-abandoned-for-every-cancel-cause.md)
**Owner decision:** #334 D1 = A (a new ADR for `POST /runs/{id}/cancel`)
**Accepted:** by the owner on 2026-12-20 (PR #343), including the six choices of this ADR: 409 `run_finished`
for a finished run; 202 with `already_requested` for a repeat; 409 `run_not_active` for a run this server does
not execute; fsync of `cancel_requested` before the cancel, else 500 `cancel_not_recorded`; whole-run cancel
only; 202 once the fact is on disk.

Product name: Tarmind (in code today: agentplane).

## Context

The runtime already knows the cause `user_cancel` (`run.CancelUserCancel`) and maps it to
`cancel_requested{scope: run, reason: user_cancel, source: api}` (`internal/runtime/cancel_request.go`). Nothing
can produce that cause: the loopback API (ADR-0019) has no route that cancels one run. A served run is cancelled
only when the sidecar's stdin closes, which stops every run with the cause `interrupt` (ADR-0060). The desktop
therefore says "quit the app to cancel" (F2.14 requirement 14), and three criteria are blocked:

- F3.4: the "API/desktop cancel request" row of the reasons table and durable criterion D6;
- F2.14-AC5: cancelling a running Agent node from the UI ends its whole process tree;
- F2.14-AC8: the real-Electron e2e step "cancel, see the run cancelled and its process tree gone".

A new route changes the public loopback API contract, so it needs an ADR (AGENTS.md "When an ADR is required").

Today the run-scoped `cancel_requested` fact is appended by a `context.AfterFunc` that runs after the run
context is cancelled. Executors watch the same context, so a process tree can already receive its termination
request before the fact is durable. Event order still holds (`cancel_requested` precedes `process_terminated`),
but D6 asks for more for the API path: the request must be on disk before anything acts on it.

## Decision

1. **Route.** `POST /runs/{id}/cancel` on the existing loopback API. It requires the same bearer token
   (constant-time check) and Host check as every other route, binds only where `serve` already binds
   (loopback), and sends no CORS headers (ADR-0019). The request has no body; a non-empty body is refused with
   400 `bad_request`. The client chooses nothing: scope is always `run`, reason always `user_cancel`, source
   always `api`. No grace, signal or force option is accepted; the grace is the sidecar's `--cancel-grace`.

2. **Responses.** Every error uses the ADR-0019 envelope `{"error":{"code","message"}}`.

   | Situation | Status | Body |
   | --- | --- | --- |
   | Live run of this server, no cancel recorded yet | 202 | `{"cancel":{"run_id","reason":"user_cancel","already_requested":false}}` |
   | Live run with a cancel already recorded (by this route or another cause) | 202 | same shape, `already_requested: true`, `reason` is the reason that was recorded first |
   | Run finished (terminal event recorded) | 409 `run_finished` | error plus `"run":{"id","status","reason"}` as recorded |
   | Run in the store but not executed by this server (interrupted, or started by another process) | 409 `run_not_active` | error plus `"run":{"id","status"}` |
   | Unknown run, or an ID the store refuses | 404 `not_found` | as `GET /runs/{id}` (`writeReadFailure`) |
   | Run written by a newer event schema | 422 `unsupported_schema` | as `GET /runs/{id}` |
   | The `cancel_requested` fact could not be stored | 500 `cancel_not_recorded` | error only |

   **Why 409 and not 200 for a finished run.** ADR-0019 answers a repeated approval decision with 409 and the
   original record, so a client learns that its request changed nothing and what the state is. A cancel that
   arrives after the run ended on its own (succeeded, failed, or cancelled for another reason) also changed
   nothing. A 200 would let the desktop show "cancelled" for a run that succeeded. The 409 carries the recorded
   status and reason, so the client can show the true outcome without a second request. The route stays
   idempotent: while the run is live every repeat answers 202, and once it has finished every repeat answers the
   same 409. No response creates a second fact.

   **Why 202.** The route records the request and starts the stop; it does not wait for the stop to end. Ending
   takes up to the grace plus the abandon bound (ADR-0061), which is minutes in the worst case. The outcome
   arrives the way every other outcome does: `run_finished` with `status: cancelled, reason: user_cancel` on
   the event stream and in `GET /runs/{id}`.

3. **Persist before acting (F3.4 D6).** The handler calls one runtime operation on the live run; the API never
   writes an event itself (AGENTS.md R6; the run's emitter owns sequence numbers). Under the run machine's cancel
   lock the operation:
   1. returns "already requested" with the recorded reason if a run-scoped `cancel_requested` exists, or
      "finished" if `run_finished` was emitted;
   2. otherwise appends `cancel_requested{scope: run, reason: user_cancel, source: api}` through the persisting
      emitter. It is a lifecycle fact, so it is fsynced before the append returns (ADR-0019, ADR-0027
      persist-before-deliver);
   3. only after that append succeeded, cancels the run context with the typed cause `user_cancel`.

   The existing `AfterFunc` path sees the fact already sent and emits nothing, so there is exactly one
   `cancel_requested`. Under a race with another cause the first recorded cause wins (F3.4 precedence rule 3);
   the route then answers 202 with `already_requested: true` and that cause's reason. If the append fails the
   context is not cancelled by this route and the answer is 500 `cancel_not_recorded`; the ADR-0019 store-failure
   rule then applies unchanged (the run is stopped because its log can no longer be written, streams end with an
   `error` event, and the run is listed with that error). The route never claims a cancel it could not record.
   Signal, deadline and sibling-failure cancels keep their current order; only the API path changes.

4. **Event schema.** No change. `cancel_requested` with `source: api` and reason `user_cancel` exist since event
   schema 13 (`internal/domain/events/cancel.go`), and `cancel_requested` is already outside the progress
   retention (ADR-0011, ADR-0028). This ADR adds no event type, field or enum value. If the implementation finds
   that it needs one (for example a request identifier), that is an event schema bump to the next free number
   at implementation time and an amendment of this ADR; the number is not fixed here.

5. **Termination.** Cancelling the run context with the typed cause takes the existing scheduler path: nothing
   new is scheduled; in-flight process trees end through the ADR-0028 contract (request, bounded grace, force,
   verify empty, per-thread liveness from ADR-0059); an executor that ignores the cancel is abandoned after the
   bound (ADR-0061); unstarted and in-flight nodes end `cancelled` with reason `user_cancel`; `run_finished` is
   `cancelled`/`user_cancel`. A Human node waiting for approval ends with the run (F2.10). Accepted siblings stay
   accepted (AGENTS.md rule 6). No new termination code.

6. **Desktop.** The Electron allowlist adds `POST /runs/{id}/cancel` with the same ID pattern as the decision
   route, and an empty key list in the body rules, so the renderer can send no body. The renderer offers Cancel
   on a running run (Inbox and run inspector), shows the request as pending until `run_finished` arrives, and
   derives the result only from events (ADR-0019: the UI never decides state). This is the cancel of
   F2.14 requirement 14 and F2.14-AC5/AC8; it replaces "quit to cancel". F2.14-AC5 speaks of cancelling a
   running Agent node: in v1 that cancels the run that contains it.

7. **Not allowed.**
   - No generic command, signal or action endpoint (`POST /runs/{id}/actions`, `/signal`, `/kill`, or a body
     that names an operation). Roadmap invariant 8 (canonical-spec §8): no endpoint executes or controls
     arbitrary commands outside a graph run.
   - No route that addresses a process, PID or process group.
   - No node-scoped cancel, no "cancel all", no resume, retry or restart through this route.
   - No client-chosen reason, source, grace or force.
   - No cancel of a run this server does not execute (a stored or interrupted run is 409 `run_not_active`).

## Alternatives considered

### Amend ADR-0028 instead of a new ADR

Pros:

- One document for every cancel decision.

Cons:

- ADR-0028 is the reason and process-ownership model; this is an API contract on top of it. The owner chose a
  new ADR (#334 D1 = A, D2 = A).

### 200 with the run state for a finished run

Pros:

- Simplest client code: every answer is a success.

Cons:

- Hides that the cancel changed nothing; a desktop could show "cancelled" for a run that succeeded. Inconsistent
  with the 409 of a repeated decision (ADR-0019).

### `DELETE /runs/{id}`

Pros:

- No sub-resource.

Cons:

- Reads as deleting history, which is `runs prune` (ADR-0027); the run and its log stay after a cancel.

### A generic action endpoint (`POST /runs/{id}/actions {"action":"cancel"}`)

Pros:

- One route for later actions.

Cons:

- A growing command surface on the API, against roadmap invariant 8; each action needs its own contract anyway.

### Cancel the context first and let the `AfterFunc` record the fact (today's order)

Pros:

- No runtime change.

Cons:

- A process can be signalled before the fact is durable; fails F3.4 D6.

### Answer only after the run has finished

Pros:

- The client learns the outcome from one request.

Cons:

- Holds an HTTP request for up to grace plus the abandon bound; the event stream already delivers the outcome.

### Keep "quit to cancel" (#334 D1 = B)

Pros:

- No new route.

Cons:

- Stops every run, with the cause `interrupt`, not `user_cancel`; F2.14-AC5/AC8 and F3.4 D6 stay blocked.

## Consequences

### Positive

- A local client can stop one run; the trace says `user_cancel` from `api`, distinct from an interrupt or a
  deadline.
- The cancel request is a durable fact before any process is signalled.
- No new termination, event or store code; the route reuses ADR-0028's path end to end.

### Negative / trade-offs

- One more mutating route on the loopback API and one more allowlist entry in Electron main.
- A store write failure turns a cancel into the ADR-0019 "could not be stored" stop, reported as 500, not as a
  clean `user_cancel`.
- A run started by another process cannot be cancelled from this server.

## Security / privacy

- Same trust boundary as ADR-0019: loopback bind, bearer token, Host check, no CORS. A web page cannot send the
  Authorization header cross-origin without a preflight, which the API does not answer.
- The holder of the token can already stop every run by closing stdin; the route grants no new power. It can
  only stop runs this server started; it cannot reach a process by number.
- Request and response carry IDs, statuses and closed-enum reasons only: no paths, environment, command lines or
  secrets.

## Compatibility and migration

Additive route. No graph, event schema or store change; existing logs and clients are unchanged. An older sidecar
answers the route with the router's plain 404; the desktop ships with its own sidecar, so the two match.

## Implementation tasks

Each task is its own issue and PR now that this ADR is accepted.

1. **Runtime.** A cancel operation on a live run: append `cancel_requested` (api, user_cancel), then cancel with
   the typed cause; idempotent; first cause wins; reports finished. Runtime tests with explicit barriers: no
   executor sees cancellation before the fact is persisted; a failing persist cancels nothing; a racing deadline
   keeps its reason; exactly one `cancel_requested`.
2. **API.** `POST /runs/{id}/cancel` with the response table above; route-inventory test; tests for 202, repeat
   202, 409 `run_finished`, 409 `run_not_active`, 404, 422, 401/421, non-empty body 400, and 500 with a
   fault-injected store. A served cancel of a fake CLI that spawns a child and ignores SIGTERM leaves no
   process (F2.14-AC5 Go half) and the store shows `cancel_requested` before `process_terminated` (F3.4 D6).
3. **Desktop.** Allowlist entry and empty-body rule (Electron unit tests); Cancel action and pending state in the
   renderer (vitest); F2.14 requirement 14 text updated.
4. **E2E.** The cancel step of F2.14-AC8.
5. **Docs.** F3.4 and F2.14 specs, `features.yaml` evidence, the API route list in the F2.5 spec, and this ADR's
   accepted marker.

## Validation

F3.4 criteria "interrupt, API cancel, run deadline and sibling failure give four distinct reasons" and D6, and
F2.14-AC5 and AC8, proved by the tests of tasks 1-4; `make check` and the race run stay green.
