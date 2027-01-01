# ADR-0097 - Resume in the desktop app

**Status:** accepted (owner, 2026-12-31, #740 D4 = A)
**Date:** 2026-12-29

## Context

ADR-0070 gave resume a command and `POST /runs/{id}/resume`; owner decision D3 on
issue #207 left a desktop control out of F3.3. On 2026-12-29 the owner asked for it
in chat. This ADR amends ADR-0070 on that point only. No resume rule changes.

A desktop control needs two things the engine did not offer: whether a resume of an
interrupted run can be attempted at all, and a way for runs started from the app to
be resumable.

## Decision

1. **The engine says whether a resume can be attempted.** `GET /runs/{id}` gives, for
   an interrupted run only, `"resume": {"available": bool, "reason": ...}`. The reasons
   are `not_resumable` (no launch manifest), `unreadable` (a manifest this engine cannot
   read) and `unsupported_platform` (Windows). It reads the manifest and nothing else.
   `available` is not a promise: every precondition of F3.3 stays with the resume, which
   refuses by code before anything is appended. The app does not decide this itself.
2. **The app decides no approval while resuming.** It sends only `retry`; the main
   process forwards no `approve` or `reject` of this route. Waiting human nodes are
   asked again and decided in the normal approval panel.
3. **Steps with an unknown result run again only on an explicit choice.** The app first
   asks with an empty `retry`. On `E_RESUME_UNCERTAIN_NODES` it lists the steps in a
   dialog, with nothing preselected and the focus on Cancel, and sends them in `retry`
   only when the person confirms.
   So that the dialog can say what a retry does, the refusal of `E_RESUME_UNCERTAIN_NODES`
   gains `steps`: for each listed node of which there is more to say, `node_id`,
   `deletes_worktree` (the worktree, with all its unfinished work, that the retry deletes) and
   `decision` (a recorded decision the node asks for again). The other members are unchanged;
   `runs resume --json` gives the same. The app never reads them out of the message.
4. **"Make runs resumable" is a Settings switch, off by default.** It starts the engine
   with `--resumable`, which stores complete graph input values, accepted output values
   and the launch settings in the run directory (F3.3 FR4). Like the other storing
   switches it takes effect at the next start of the app and stays off while a listed
   redaction variable is unset. It is not passed on Windows.

## Alternatives considered

### A resume dry run behind the `resume` member

Pros:

- The button would appear only when a resume would be accepted.

Cons:

- A read of a run would take its lock, read the workspace and Git refs, and its answer
  could be stale at once. The refusal after a click says the same with current facts.

### Make desktop runs resumable by default

Pros:

- Every interrupted run could be resumed.

Cons:

- Unredacted values would be stored without a choice; ADR-0070 made persistence opt-in.

## Consequences

### Positive

- An interrupted run of the app can be continued without a terminal.

### Negative / trade-offs

- A button can end in a refusal (another folder, a changed graph, a live process).
- `serve` resumes only a run recorded in the directory it works in. A run started when the
  app's engine worked elsewhere is refused with the command to use.
- With the switch on, a run whose Agent workspace contains the run store is refused at
  start (`store_in_workspace`), as for `run --resumable`.

## Compatibility and migration

One optional member of `GET /runs/{id}` and one of a resume refusal. No event, schema or storage change. Runs started
before the switch was on stay as they were: not resumable.

## Validation

Tests of F3.3a, and an end-to-end step that kills the engine of the app during a run and
resumes the run from the app.

## Amendment (2027-01-01, accepted by the owner)

Found in the review of the first implementation:

- **The question is asked again.** Right before the app sends the confirmed steps, it asks with an
  empty `retry` once more. When the engine names other steps, worktrees or decisions than the dialog
  showed, nothing is sent and the dialog is shown again with the new answer.
- **Worktree paths are masked** in `steps` as in the message. While a secret of the graph is not set
  the path is `***`, never absent, so the dialog still says that a worktree is deleted.

Trade-offs:

- Resume helps after a crash, a kill or a power loss, not after quitting. Quitting Tarmind cancels
  its running runs, and a cancelled run cannot be resumed (ADR-0091). This does not change what
  quitting does.
- `runs prune` never removes an interrupted run, so the unredacted values of one that is never
  resumed stay until someone deletes the run's folder.
- A resume and a second crash through another client between the last question and the confirmed
  request is not seen, nor is another worktree while both paths are shown as `***`. Closing this
  needs a value of the engine that the request must match.
- The empty `retry` can itself resume the run when another client settled the listed steps
  meanwhile. It runs no step with an unknown result again.
