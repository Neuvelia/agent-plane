# ADR-0070 - Resume and recovery semantics for interrupted runs

**Status:** accepted
**Date:** 2026-11-27
**Accepted:** by the owner on 2026-12-21 (PR #208), together with the F3.3 spec decisions: value
persistence is opt-in with `--resumable` (alternative C rejected); no `recovery: replay` declaration in v1;
no resume with a changed graph (a later feature, with an ADR).
**Amendment (2026-12-22, owner decision F3.3-Q8 = a, in chat):** `runs resume` with an uncertain node and no
`--retry` for it is refused before any append, and the run stays `interrupted`. Decisions 3 and 6 below were edited
to say so; each records what it replaces.
**Amendment (2026-12-22, owner decisions F3.3-Q6 = a, Q7.1 = a, Q7.2 = a, in chat):** a run with a pending cancel is
finished `cancelled` by resume (decision 3); a resumable run also stores its graph input values and launch context
(decision 4); every run started without `--resumable` is refused (decision 4, Consequences, Compatibility).
**Amendment (2026-12-23, F3.3-Q9 = a, Q11 = a):** a run whose log holds a failed node is only finished
`failed` (decision 3); a resume that only finishes the run checks no value, workspace or integration ref and leaves the
ref as it is (decisions 4 and 5). Q9 narrows the Q6 amendment to logs without a failed node.
**Amendment (2026-12-23, F3.3-Q12 and the worktree of an uncertain unit):** a run whose nodes all succeeded and that
has a graph output without a recorded value is finished `failed` (decision 3); a finishing resume keeps or removes an
uncertain unit's worktree by the recorded retention setting (decision 5).
**Amendment (2026-12-23, owner decision F3.3-Q10 = b, in chat):** `--approve` / `--reject` also decide, in advance, a
human node that has yet to ask (decision 3). This replaces Q10 = a, recorded earlier the same day.
**Amendment (2026-12-24, owner decisions F3.3-Q14 = a, Q15 = b):** `--retry` is refused while what an abandoned node
run changed outside its scope still differs from its baseline, and those facts raise a later approval level
(decision 3); secret values are not compared between the two processes, which only warns (decision 7).
**Amendment 2026-12-26** (section below): where the store of a resumable run may lie, which binaries a resume
starts and which graph copy it checks. Implemented as recommended; owners may object in review.
**Amendment (2026-12-27, decided by the owner on 2026-12-27):** an uncertain node that the execution policy had blocked in
enforce mode is not run again (decision 3). This replaces a trade-off of the 2026-12-24 amendment.
**Amendment (2026-12-28, owner decision on #533, [ADR-0091](0091-hangup-interrupts-a-resumable-run.md)):** a hangup (SIGHUP) leaves
a resumable run `interrupted`, with `run_interrupted` in the log; resume ignores that event and classification is
unchanged.
**Amendment (2026-12-29, [ADR-0097](0097-resume-in-the-desktop-app.md)):** the desktop app gets a Resume
control, which owner decision D3 on #207 had left out. It adds the optional members `resume` of `GET /runs/{id}` and `steps`
of `E_RESUME_UNCERTAIN_NODES`; no resume rule changes.
**Amendment (2026-12-31, F3.3-Q13, accepted by the owner on 2027-01-01, #713 D1 = A):** a graph
output that reads a succeeded node without a recorded value finishes the run `failed` also while other nodes are
unfinished (decision 3).
**Feature:** F3.3 (issue #207)
**Builds on:** ADR-0027 (event log is the durable state; `interrupted` is derived), ADR-0017 (human node), ADR-0024 (worktree isolation), ADR-0015 (immutable acceptance)

## Context

ADR-0027 made the event log the run's durable state and deferred recovery to
F3.3. ADR-0017 accepted that a waiting human node dies with its process. The
roadmap requires that completed nodes are not executed again after a restart
(F3.3-AC1), and that an uncertain command with a side effect is not replayed
automatically (F3.3-AC2). Two facts make this non-trivial:

- **Accepted values are not in the log.** F2.3-E6 values are opt-in, bounded
  and redacted, so they cannot rehydrate inputs.
- **The log cannot tell** whether a started node's side effects happened.

## Decision

1. **Resume is explicit and same-ID.** `agentplane runs resume RUN_ID` (and the
   API `POST /runs/{id}/resume`) applies only to a derived `interrupted` run.
   It appends to the same log; there is no new run ID and no automatic resume.
   *Amendment 2026-12-27 (implemented as recommended; owners may object in
   review):* the command and the route share the preconditions, but `serve` runs
   several runs in one process, so its own settings are ceilings. The route
   (1) resumes only a run whose recorded workspace is the directory `serve`
   works in, except to only finish it; (2) runs Agent nodes only with its own
   adapters and registered workspaces (ADR-0060); (3) uses the strictest of the
   recorded, the logged and its own policy mode, the lower concurrency and both
   redaction sets. So it resumes in enforce mode, with a warning, a run whose
   manifest is weaker than its log, which the command refuses. Accepted
   trade-off: after an enforcing `serve` resumed an `audit` run whose graph does
   not enforce, only the route can resume it.
2. **The graph must be identical.** The recorded graph file is re-read and its
   semantic `graph_version` must match. Otherwise resume is refused. Approvals
   and acceptance never carry over to a different graph.
3. **Classification is a pure function of the log.**
   - Succeeded nodes are **kept** and never executed.
   - Nodes never started are **pending**.
   - Nodes started without a terminal event are **uncertain**: they run again
     only with an explicit `--retry NODE`, under a new node-run ID linked to
     the old one. If an uncertain node has no `--retry`, resume is refused with
     `E_RESUME_UNCERTAIN_NODES`, which lists every uncertain node, sorted. The
     run stays `interrupted` and can be resumed with `--retry`. A resume that
     only finishes the run and starts no node is not refused for this reason.
   - Waiting human nodes return to waiting and can be decided with
     `--approve` / `--reject`.
   - Failed and skipped nodes are unchanged.
   - A run-scoped `cancel_requested` without `run_finished` is a **pending run
     cancel**: resume appends `run_resumed`, finishes the run `cancelled` with
     the recorded reason and starts or retries no node (amendment 2026-12-22,
     F3.3-Q6 = a; this case was not decided before). The refusal of a run
     without `--resumable` (decision 4) comes first. Since 2026-12-23 this holds
     for a log without a failed node (F3.3-Q9 below).

   There is no `recovery: replay` declaration in v1.

   *Amendment 2026-12-22 (owner decision F3.3-Q8 = a):* this replaces "they
   become `needs_intervention` with reason `uncertain_side_effect`". That
   outcome was terminal, so one resume without the flag would have made the
   run impossible to resume with `--retry`. Accepted trade-off: independent
   pending nodes wait for the decision too, and an operator who does not want
   to retry cannot continue the run.

   *Amendment 2026-12-23 (F3.3-Q9 = a):* if the log already holds a failed
   node, resume only finishes the run `failed`: it starts no node and needs no
   `--retry`. Pending nodes end `skipped`, as in the live scheduler. Uncertain
   and waiting nodes had started and their own result is unknown: this
   amendment decides that they end `cancelled`, with the recorded cancel reason
   if there is one and otherwise `sibling_failed`. A failed node wins over a recorded run cancel and over a
   used-up run limit, as in the live scheduler; this narrows the F3.3-Q6
   amendment above to logs without a failed node. It also replaces "Failed and
   skipped nodes are unchanged" as the whole rule for a failed node: its state
   is still unchanged, but no other node runs after it. Reason: a live run is
   fail-fast, so planning the remaining nodes would run work that the
   uninterrupted run would never have run.

   *Amendment 2026-12-23 (owner decision F3.3-Q10 = b):* `--approve` /
   `--reject` decide a waiting node and, in advance, a pending human node or an
   uncertain one named in `--retry`. For any other node they are a usage error.
   This replaces Q10 = a (waiting nodes only, because only a request the
   operator could have seen should be decided), which was never released.
   Reason: `agentplane run` accepts decisions in advance and, without a
   terminal, requires one for every human node (ADR-0017). The decisions of the
   first launch are not recorded, so under (a) such a run could not be resumed
   without a terminal. Accepted trade-off: the operator approves a request
   whose context they have not seen, as with `agentplane run`.

   *Amendment 2026-12-23 (F3.3-Q12):* if every node succeeded and a graph output
   reads a port with no `value_ref` entry, resume only finishes the run
   `failed` with failure kind `graph_output`, after a recorded cancel and a
   used-up run limit. A recorded entry whose file is missing or corrupt still
   refuses the resume, and so does a log with an unfinished node. The log cannot
   tell why an entry is absent: the node never produced the port (a live run
   ends `failed`/`graph_output`), or the value file could not be written (a live
   run would have ended `succeeded`). The operator is told only that the output
   has no recorded value. This replaces the refusal of decision 4 for this case.
   Reason: the value cannot be recovered either way, so the run could never
   leave `interrupted`.
   *Amendment 2026-12-31 (F3.3-Q13; accepted by the owner on 2027-01-01, #713
   D1 = A, cancelled steps without a reason included):* the F3.3-Q12 finish also applies when a node is
   pending, waiting or uncertain. This replaces "so does a log with an
   unfinished node" above. A succeeded node does not run again, so a graph
   output that reads it without a `value_ref` entry can never be produced, and
   refusing kept the run `interrupted` and unprunable for good. No node starts.
   Pending nodes end `skipped`. Waiting and uncertain nodes end `cancelled`,
   an open attempt first; no approval decision is recorded. They have **no**
   cancel reason: no node failed and nothing asked the run to stop, so
   `sibling_failed` would record a failure that did not happen. A failed node, a
   recorded run cancel and a used-up run limit still come first. A recorded
   entry whose file is missing or corrupt, and a value that only a remaining
   node reads, refuse the resume as before. `--retry`, `--approve` and
   `--reject` are checked as usual and have no effect. A warning
   (`graph_output_unrecorded`) names which output reads which port: the command
   prints it before anything is appended, and the API returns it with its `202`,
   after `run_resumed` is durable. A resume cut during this finish ends the run
   the same way when repeated, unless the run limit is used up by then.
   Alternatives: run the remaining nodes and then fail (they cost work and side
   effects for a run that cannot succeed); keep refusing.
   *Amendment 2026-12-24 (owner decision F3.3-Q14 = a):* a retried node run
   starts with a new baseline, so `--retry` is refused
   (`E_RESUME_SCOPE_VIOLATION`) while a path that the node's own abandoned,
   red `changed_files_scope` checks cover still differs, in the index or in the
   working tree, from the baseline commit. Nodes that share a workspace share
   `HEAD`, so a path is compared with the baseline of the oldest abandoned red
   check of any of them that covers it (names it, or has an incomplete record
   and the path is outside the scope): a later baseline can already hold the
   forbidden change. The check of a node that is not retried does not count for
   a path that a node run accepted after it may have changed; those of every
   retried node count, so one path never gets two baselines. No baseline holds the uncommitted
   accepted work of other nodes, so an unnamed path they may have changed is not
   checked, and a named one refuses without a restore command; the operator
   decides (no content snapshot is kept). The changed files and
   out-of-scope findings of abandoned node runs are also inherited by the blast
   radius, beside the facts of the accepted run, so they only raise the level.
   *Amendment 2026-12-26 (implemented as recommended; owners may object in
   review):* this covers every attempt and every scope check of those node runs,
   and an attempt that recorded no changed files, such as the one that was cut
   off, or a check that could not run counts as `facts_missing`.
   Reason: a retry could otherwise turn a red check green with the forbidden
   file in place, and lower an approval level. The comparison runs no filter
   driver and fetches nothing, because the abandoned process may have left the
   repository configuration changed. Accepted trade-offs: only recorded facts
   are seen (a cut-off attempt has none); without a content snapshot a change of
   the operator's own in a listed file has to be set aside, and one that the run
   overwrote can count as clean (a warning says so); when the record is
   incomplete every unignored change outside the scope counts, and ignored files
   it does not name are not checked (a warning says so); content is compared as
   Git would store it, so attributes can hide a byte difference; a commit that holds the
   change stays; a missing baseline commit cannot be overridden. (Until 2026-12-27
   also: results without a baseline commit, `secret_in_workspace` and
   `policy_violation`, refuse nothing. In enforce mode the next amendment
   replaces that; in audit mode it still holds.)

   *Amendment 2026-12-27 (decided by the owner on 2026-12-27, option (a) "refuse
   the retry"):* an uncertain node whose last node run holds a result that
   blocked it in enforce mode is not run again: resume is refused with
   `E_RESUME_POLICY_BLOCKED`, with or without `--retry`. Such a result is a red
   `execution_policy` check, a red `secret_in_workspace` check of a node run
   evaluated in enforce mode, or the `policy_violation` with outcome `blocked`
   that is recorded between the two. The refusal names the node, the recorded
   reason and evidence, never the secret, and what to do. Reason: the outcome of
   the node was decided before the process died; the scan window of a new node
   run would not see the file that is already there, so the run ended
   `succeeded` with the secret still in the workspace. What audit mode recorded
   blocks nothing. A resume that only finishes the run is exempt, as for every
   check of a node that would start. Accepted trade-off: cleaning the workspace
   does not lift the refusal, because the log keeps the result. The operator
   removes the cause and starts a new run; this one stays `interrupted`, and
   `runs prune` keeps it.
4. **Values are persisted separately from events.** Runs started with
   `--resumable` write each accepted output once as
   `values/SHA256.json` (mode 0600) in the run directory. The acceptance event
   records `value_ref`. Resume verifies the hash before use. Missing or corrupt
   values refuse resume and never trigger silent recomputation.

   *Amendment 2026-12-22 (owner decisions F3.3-Q7.1 = a, Q7.2 = a):* the log
   does not hold what a new process needs to continue. A run started with
   `--resumable` therefore also stores its graph input values the same way, and
   its launch context in a private, versioned manifest `resume.json` (mode 0600,
   written before `run_started`, no secret values). The manifest is untrusted
   input: it is validated like the flags of a new run. A run started without
   `--resumable` has no manifest, so its resume is always refused.

   *Amendment 2026-12-23 (F3.3-Q11 = a):* this replaces "missing or corrupt
   values refuse resume" for a resume that only finishes the run (a pending run
   cancel, a failed node, a used-up run limit, and since F3.3-Q12 a graph
   output without a recorded value). Such a resume is exempt from the
   value, workspace and integration-ref checks, because it starts no node and
   reads none of them. Every other precondition stays. Reason: a run whose
   values or workspace are lost could otherwise never leave `interrupted`, and
   `runs prune` would never delete it.
5. **Isolated units:** kept units are already integrated on the run-scoped ref.
   An uncertain unit's worktree is discarded and never integrated.

   *Amendment 2026-12-23 (F3.3-Q11 = a):* a resume that only finishes the run
   never moves or deletes the integration ref, also where another resume would
   reset it. An uncertain unit that reached the ref before the crash therefore
   stays on it, and the difference from the kept tip is reported. Reason: this
   resume builds nothing on the ref, and leaving it loses nothing.

   *Amendment 2026-12-23 (worktree of an uncertain unit):* in a resume that only
   finishes the run, the unit's worktree is treated like that of a cancelled node
   in a live run: the recorded `--retain-worktrees` setting decides (`failed`,
   the default, and `always` keep it, `never` removes it). It is never
   integrated. "Discarded" above applies to the worktree of a unit that
   `--retry` runs again. Reason: such a resume cancels the node, and a cancelled
   node's files are kept by default for the operator to inspect.
6. **Events:** `run_resumed` is appended first, with the runtime version and the
   node lists. This is an additive schema bump.

   *Amendment 2026-12-22 (owner decision F3.3-Q8 = a):* the reason
   `uncertain_side_effect`, which this decision added to `needs_intervention`,
   is dropped before any release: nothing would emit it. No event schema
   contains it.
7. **Every refusal leaves the log byte-identical.** Refusals are checked before
   any append, under the run lock.

   *Amendment 2026-12-24 (owner decision F3.3-Q15 = b):* a secret whose value
   changed between the two processes is not a refusal. A resume that starts
   nodes in a run with redactions or graph secrets warns. Nothing is stored to
   compare values with. Accepted trade-off: an old value that a node printed
   into a value file is no longer redacted and can reach the local log and the
   output of the command (stdout, `--json`). The case
   needs a crash, a rotation and such a print; detecting it would need a private
   key file per run.

## Alternatives considered

### A. Replay uncertain nodes automatically

Pros:

- Fewer operator steps.

Cons:

- Violates F3.3-AC2.
- Duplicates side effects: appends, pushes, Agent edits.

### B. Store accepted values inside events

Pros:

- One file.

Cons:

- Raw values (possibly sensitive, possibly large) enter the trace. That
  contradicts the event rules ("never place raw secrets in events") and the
  bounded-event design.

### C. Persist values for every run by default

Pros:

- Every run is resumable.

Cons:

- Sensitive outputs land on disk for every run.
- Disk use grows.

Rejected by the owner (2026-12-21): persistence is opt-in.

### D. Resume as a new run that copies kept results

Pros:

- No change to closed logs.

Cons:

- Splits one logical run across two IDs.
- Approvals and history become harder to follow.
- Contradicts "accepted output is immutable for the current run".

## Consequences

### Positive

- A crash or a late approval no longer costs completed work.
- Uncertainty is visible and decided by a person.

### Negative / trade-offs

- Only runs started with `--resumable` can be resumed (amended 2026-12-22;
  before: only those could resume past a kept node with pending dependents).
- A run without `--resumable` that was interrupted, also in the middle of a
  cancel, stays `interrupted`, and `runs prune` never deletes it.
- Value files and the manifest are a second sensitive artifact per run and must be excluded
  from export (F3.7) and diagnostics (F3.11).
- The F3.2 reducer and the desktop must understand a log with more than one
  process segment.

## Compatibility and migration

Additive. Runs without `--resumable` behave as today, and resume is always
refused for them. Older logs are readable but cannot be resumed (both amended
2026-12-22).

## Validation

F3.3 acceptance criteria with SIGKILL at barriers (no sleeps), including a
second interruption, and the human-wait scenario of ADR-0017 completing after a
process restart.

## Amendment 2026-12-26

**Rule:** a resume trusts only what the nodes of the run could not have written, as far as the product can tell.
Implemented as recommended; owners may object in review.

**Why it changed.** Decision 4 treats the manifest as untrusted input and checks it "like the flags of a new run".
That is not enough where the check ends in starting a program, and the default store path `.agentplane/runs` is
relative to the working directory, so it often lies inside the workspace that Agent nodes work in.

1. **Store placement.** `run --resumable`, and `serve --resumable` where it starts a run, refuse before anything
   starts a store directory that is equal to or inside the workspace of an Agent node without `isolation: worktree`
   (reason `store_in_workspace`, with a directory outside it as the remedy). `runs resume` and
   `POST /runs/{id}/resume` apply the same check to the graph (`E_RESUME_STORE_IN_WORKSPACE`), so a run stored
   that way earlier cannot be resumed. Paths are compared by file identity, along every directory the
   path goes through with each link followed one hop at a time, so links and letter case do not change the answer.
   A resume that only finishes the run starts nothing and is not refused, like the other start checks.
2. **Adapter binaries.** `runs resume` starts only the binaries its own `--<id>-bin` flags name (the flags of
   `run`, `--opencode-model` included). A remaining Agent node without its flag is refused before any process
   starts, and the recorded path is never probed. Another path than the recorded one is allowed and announced
   (`adapter_binary_changed`). A resume that starts no Agent node needs no flag; for this, the loop preflight of a
   resume no longer asks for the adapter of a kept node. `serve` already ran only its own adapters.
3. **Graph copy.** The stored `graph.yaml` must have the recorded `graph_version` too.
4. **Recorded decisions.** The resume names each human decision it takes over from the log: node, decision and
   time (`decision_from_record`). A log in which a human node succeeded or was rejected without the
   matching `approval_decided` of that node run is inconsistent and refused.

**Not covered.** Shell nodes and command Gates run with the user's rights and can write any store; an isolated Agent
is not a sandbox either; a store shared by several graphs is checked only against the graph of the run at hand; and
the graph file itself can lie in a workspace. Nothing signs the log or the manifest.
