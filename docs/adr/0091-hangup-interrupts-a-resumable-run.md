# ADR-0091 - A hangup interrupts a resumable run instead of cancelling it; event schema 25

**Status:** accepted (owner, 2026-12-28: option A in all three choices below)
**Date:** 2026-12-28
**Features:** F3.4 (#533, follow-up of #509 and PR #530), F3.3
**Owner decisions (2026-12-28, in chat):** #533 D1 = A: after a hangup the processes are stopped and the log ends
without a final event, so the run reads `interrupted` and `runs resume` works as today. #533 D2 = A: this holds for
SIGHUP only; SIGTERM and Ctrl+C stay a deliberate cancel. A run without `--resumable` is cancelled with exit 130.
**Amends:** [ADR-0028](0028-cancel-timeout-reasons-and-process-ownership.md) (a signal no longer always ends in
`cancelled`), [ADR-0070](0070-resume-and-recovery-semantics.md) (an interruption can be deliberate and recorded) and
[ADR-0027](0027-durable-run-state.md) decision 2 (its rejection of a recorded interruption)

## Context

Children run in their own process groups, so a closed terminal or lost SSH session kills only the runner:

| Build | After SIGHUP on a `--resumable` run | `runs resume` |
|---|---|---|
| `main` | killed by the signal; the node's processes live on; `interrupted` | refused (`E_RESUME_ORPHAN_ALIVE`) until they are stopped, then works |
| PR #530 | exit 130, no process left; `cancelled` | refused for good (`E_RESUME_TERMINAL`) |

We want the processes gone and the run resumable. Facts of the code that shape the answer:

- `interrupted` is derived: no `run_finished` and a free run lock (ADR-0027). Resume takes only such a run.
- A run-scoped `cancel_requested` without `run_finished` is a pending cancel: resume finishes the run `cancelled`
  (ADR-0070, F3.3-Q6). A node recorded as `cancelled` without a cancel of the run makes resume refuse. So neither
  fact may be written for a hangup.
- Event payloads are decoded strictly: an unknown field, reason or type is a corrupt log at the same schema number and
  an unsupported one at a higher number (ADR-0027 decision 3).

## Decision

### 1. When it applies

The first signal of the process is a SIGHUP and the run stores accepted values (`run --resumable`, `runs resume`
or `serve --resumable`). The run is then **suspended**: it is stopped like a cancel, but not ended. In every other case nothing changes from
PR #530. A SIGHUP that was ignored at the start (`nohup`) stays ignored.

### 2. A new event records the reason

`run_interrupted {"reason": "hangup"}`, first event schema **25**. It is run-scoped, has no node correlation, and
`reason` is a closed vocabulary with one value. It takes the place of the run-scoped `cancel_requested`: appended once
per run and process, when the stop begins and before the terminal facts of the nodes, never after `run_finished`.

It is evidence, not state. `interrupted` stays derived as in ADR-0027, and resume ignores the event. ADR-0027 rejected
a recorded interruption because it needed a writer on a dead run's log; here the live runner writes it. A crash has no
such event, so the trace tells the two apart. A runner killed during the grace leaves the event and its process record.

### 3. What may follow it, and what resume makes of it

Nothing new starts. The log may still get facts of node runs that had started; it gets no `cancelled` node, no
`skipped` node and no `run_finished`, except under "failed" below.

| At the hangup | Written afterwards | On resume |
|---|---|---|
| Node or attempt that we stop | logs, `process_terminated`, evidence, diff, `attempt_finished: cancelled`; no node end | uncertain, needs `--retry` |
| Node whose work ended before the stop, or that ends by itself during it, with success | its checks and `node_finished: succeeded` with `value_ref`, as during a cancel today | kept |
| Isolated unit accepted but not integrated yet | no `workspace_integrated`, no node end | uncertain |
| Waiting approval | nothing; it stays undecided | waiting, asked again |
| Decision given at the same moment | `approval_decided`, no node end | uncertain, asked again with `--retry` |
| Never started, ready included | nothing | pending |
| Failed by itself, or blocked by the policy | node end, the other nodes, `run_finished: failed` | the run has ended |

- **A stopped node is uncertain even if it exits 0 after our SIGTERM.** Our record says we stopped it (ADR-0028), and
  nothing proves that its work was complete. Only a leader that had certainly succeeded before the signal is accepted.
- **Failure still wins** (F3.4 precedence, F3.3-Q9): a resume could only finish that run `failed`.
- **The workspace scan of a stopped node is not run and records nothing**, as for a cancel. A secret that the node had
  already written is then not reported by its retry either, as after a crash. A node that succeeded but whose
  workspace was never scanned counts as stopped. An observed policy, secret or Git control file finding stays the
  node's own failure.
- If every node had succeeded, the run still stays `interrupted`; the resume starts nothing and finishes it.

### 4. Processes

Same path, grace, forced kill, verification and abandon bound as a cancel (ADR-0028, ADR-0061). If the stop itself
fails (a leak, or an executor that ignores it), that is not a failure of the node: `process_terminated` with its
leaked count or `executor_abandoned` is recorded, the node stays uncertain, and the kept process record makes resume
refuse with `E_RESUME_ORPHAN_ALIVE` while the process lives. If the log fails meanwhile, the stop goes on, the command
exits 1 and the run reads `interrupted`, possibly without its reason.

### 5. Worktrees and refs

The worktree of an uncertain unit is neither released nor removed, whatever `--retain-worktrees` says; that setting
applies to node runs that ended. The integration ref and unit refs stay. Resume treats them as after a crash: `--retry`
deletes the worktree with a warning and resets a ref that is ahead of the log (ADR-0070 decision 5).

### 6. More than one cause

- **The first cause decides** (F3.4 precedence). SIGHUP, then SIGTERM or Ctrl+C: stays suspended, the second signal
  skips the rest of the grace, a third ends the process. SIGTERM or Ctrl+C, then SIGHUP: stays cancelled, and the
  SIGHUP shortens nothing. Repeated SIGHUPs count once.
- A run or user cancel recorded first stays a cancel. A run limit that passes during the stop changes nothing: resume
  measures the time used and finishes the run if none is left. A node deadline that fired just before the hangup
  leaves that node uncertain, unless its end was already recorded.
- Before `run_started` nothing is stored and the exit code is 130. During the checks of `runs resume` the log stays
  byte-identical. A resume that only finishes the run finishes it. After `run_finished` nothing is added.
- A resumed run can be suspended again; each process appends its own event.

### 7. Exit code, output and readers

- Exit **130**, also with a dead stdout or stderr. stderr gets, when it can be written, "Run interrupted (hangup)" and
  the `runs resume` command with the store. `--json` has status `interrupted`; this is a result of the command, not a
  status an event can carry.
- `runs show` prints the event. `runs list`, the API and the export say `interrupted` as after a crash. The export's
  `reason` stays empty, because it is that of `run_finished`. `summary.json` is not written: it only describes finished runs.
- The desktop ignores unknown event types apart from listing them, so it shows the run as interrupted. A text that
  names the hangup is later work.
- An older build reports **every** run of the new build as `unsupported` and never changes it, as with each bump.

### 8. A terminal that dies before its signal arrives, `serve` and Windows

A closing terminal ends the input and fails the output just before its SIGHUP arrives. Three places react to that by
themselves, and for a resumable run each would now cost the run:

- **The approval prompt** reads the end of its input. PR #530 already waits 250 ms for the signal.
- **`--watch`** cancels the run, without a typed cause, when it cannot write. With a node that prints steadily this
  came first in 15 of 15 real hangups, so without a rule here the run would still end `cancelled`.
- **`serve`** (choice 3) takes the end of its stdin as a deliberate stop. In a terminal this came first in 20 of 20.

Rule: each waits for the signal before it acts, 250 ms, or up to 5 s when the stream was a terminal and no longer is.
A terminal attribute query fails after a hangup and still works after Ctrl+D. If no signal comes, they act as today.
`serve` waits only when its stdin was a terminal, so the desktop, which closes a pipe to end the engine, is not
affected. It passes the cause of a signal on to its runs, and its exit code stays 0. The implementation must apply the
rule to `run`, `runs resume` and `serve` alike.

- Windows never raises SIGHUP and has no resume. Go reports a closed console as SIGTERM, so the run is cancelled.
  (Proposed on 2026-12-31, not confirmed by the owner: once resume works on Windows, a closed console there counts as a
  hangup; ADR-0083, "Amendment 2026-12-31", A8.)

### 9. Lock, `runs prune`, `runs orphans`

The lock is held until the last fact is written, so the run reads `running` during the grace. `runs prune` never
deletes an interrupted run, as today. A clean stop removes the process record (ADR-0083), so `runs orphans` has nothing
to report and resume prints its existing `no_record` warning. We keep the warning: a missing record alone does not
prove that one was ever written.

## Choices decided by the owner

Decided 2026-12-28 in chat: A in all three.

1. **How the reason is recorded: A.** A: the new event and schema 25. B: no bump; a node-scoped
   `cancel_requested {reason: interrupt, source: signal}` for each running node. Today's builds read that and resume
   correctly, but it does not name the hangup, and it records nothing when no node runs.
2. **SIGTERM or Ctrl+C after a SIGHUP: A.** A: the run stays resumable, the signal only skips the grace. B: the later signal turns it into a cancel. Under B a session end that sends both signals at
   once would mostly lose the run.
3. **`serve --resumable`: A.** A: the same rule (on `main` such a run stays resumable today). B: only
   `run` and `runs resume`; a hangup of `serve` cancels its runs.

## Alternatives considered

- **An optional field or a new reason on `cancel_requested`.** No saving: strict decoding needs the schema bump
  anyway, and a run-scoped cancel means "finish as cancelled" to every reader, the desktop included.
- **A file beside the log.** Contradicts ADR-0027: the log is the only authoritative state. A lost or stale file would
  give a wrong reason, and API and export would need a second source.
- **Only the message.** Smallest, but after a hangup nobody reads it, and the trace could not tell a hangup from a
  crash ("trace is part of correctness").
- **Finish as `cancelled` and let resume accept it (#533 D1 = B).** Rejected by the owner. It would add events after
  `run_finished`, which the store treats as corruption.
- **Leave SIGHUP unhandled for resumable runs.** Keeps the run but leaves its processes working unattended (#509).
- **Mark stopped nodes as safe to rerun.** We know that we stopped the process, not what it had already done.

## Consequences

Positive: a dropped connection costs only the work in progress; a node that had finished beside a slower one, which a
crash would leave uncertain, is kept; the trace says why the run stopped.

Negative: the same signal has two outcomes, depending on `--resumable`; every stored run needs a build that reads schema
25; a run nobody wants to resume stays in the store, as after a crash; a new way to end the scheduler without
`run_finished` must also stop live delivery, or a `--watch` run could write to a closed channel.

## Compatibility and migration

Graphs, launch manifest and value files are unchanged. Logs of schemas 1 to 24 read as before and can be resumed. The
CLI exit codes keep their numbers; `--json` of `run` and `runs resume` gains the status `interrupted`.

The implementation also changes: the F3.4 spec (reasons table, "Signals" item 4, which now says that a hangup ends the
run as `cancelled`), the F3.3 spec (preconditions, "Interruption"), the F2.5 spec (`serve` and SIGHUP), README (exit
codes, the signal section, `--resumable`), `docs/architecture.md` and the canonical spec (event table, schema 25),
`cmd/agentplane/AGENTS.md`, the roadmap registry, schema fixtures and goldens, and the description of PR #530 (its
first known limitation). ADR-0027, ADR-0028 and ADR-0070 carry dated amendments.

## Validation

CLI tests send a real SIGHUP to the built binary on Linux and macOS, synchronised by FIFOs, not sleeps:

1. Resumable run, one finished and one running node: exit 130, no child alive, last events `run_interrupted` and the
   facts of decision 3, no `run_finished`, status `interrupted`. Resume without `--retry` is refused with the log
   byte-identical; with it the run succeeds and the finished node ran once.
2. Real terminals that are closed: a waiting approval stays undecided and `runs resume --approve` finishes the run;
   `--watch` with steady output is interrupted, not cancelled. Ctrl+D still ends the node as undecided.
3. The same graph without `--resumable`: `cancelled` / `interrupt`, exit 130, no `run_interrupted`.
4. SIGHUP then SIGTERM: suspended, the grace is cut short. SIGTERM then SIGHUP: cancelled. SIGHUP twice: full grace.
5. Two isolated units, hangup in the second: its worktree and the refs stay, also with `--retain-worktrees never`; the
   resume integrates it on top of the first.
6. A sibling that had succeeded is kept; one that had failed ends the run `failed`; one that exits 0 on our SIGTERM is
   uncertain.
7. SIGHUP before `run_started`, during the checks of a resume (log unchanged) and during a resumed run (a second event).
8. Dead stdout and stderr with text, `--watch` and `--json`; ignored SIGHUP; `serve --resumable` by signal and by a
   closed terminal, against a closed stdin pipe (cancelled).

Runtime tests with fakes: a failed stop, an ignoring executor, a log that fails at each event of the stop, a node
deadline and a run limit racing the hangup, and live delivery that ends. Event tests: schema 25 fixture, the event
rejected below 25 and with node correlation.
