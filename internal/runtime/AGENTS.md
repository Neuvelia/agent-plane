# Runtime package guidance

The root `AGENTS.md` still applies. This file adds rules for
`internal/runtime/` source and tests.

## Find the owner

| Concern | Start here |
| --- | --- |
| Run setup and graph/input preflight | `preflight.go`, then `scheduler.go` |
| Readiness, batch barriers, terminal states | `schedule.go` (the run loop), `scheduler.go`, `state.go`, `result.go` |
| Worker dispatch; recording of each result when its node ends, and the turn of an isolated unit (ADR-0106) | `batch.go` (`startWorkers`), `record.go` (`recordRound`, `recordResult`, the turns), `accept.go` (`acceptResult`, one result), `accept_attempt.go` (outcome and retry of one attempt) |
| Bounded attempts, Gate observations, accepted units | `loop.go`, `gate.go`, `unit.go` |
| Check baseline of a loop before attempt 1 (F1.4c, ADR-0067): a batch round of its own, classification, codes for a check without one; not the F1.8 Git baseline | `check_baseline.go`, called from `batch.go` and `accept.go` |
| Golden proof after a red baseline (F1.4c, ADR-0067): `GoldenWorkspaces` port, preflight, the temporary worktree owned by the worker and its removal | `golden.go`, called from `preflight.go` and `check_baseline.go` |
| Attempt check that could not run (exit 126 or 127, ADR-0042 amendment): `check_broken`, no retry | `check_broken.go`, called from `accept_attempt.go` and `secret_scan.go` |
| Human approval and cancellation | `human.go` |
| Workspace identity and changed-file baselines | `workspace.go`, `loop.go` |
| Bounded progress, logs and redaction | `progress.go`, `log_redactor.go` |
| Opt-in artifacts: Shell logs (F3.5) and the complete output of `test_command` checks (F3.5a, ADR-0099), taken from the `CheckCapture` after redaction and before the evidence bound; the golden proof keeps none | `shelllog.go`, `checkoutput.go` |
| Redaction set for resolved secrets and `--redact-env` values, with the same forms from `internal/domain/secrets.Forms`: raw and, from 8 bytes up, hex, percent, Base64 (three alignments), JSON-escaped, both line endings and each line (from 8 bytes, no armor lines) of a multi-line value; bounded to 64 resolved secrets, and to 16 KiB and 512 forms per value, with the structured `secret_redaction_bound_exceeded` preflight error, whose path is `secrets.<name>` or `redact_env[<position>]`; the redactor indexes forms by first byte (F3.8, ADR-0029) | `redaction_set.go`, `log_redactor.go` |
| Result redaction (C4.5): `runMachine.snapshot()` presents redacted copies of `Result.Outputs`, `Nodes[].Outputs` and `Failure.Err` from the same set; accepted outputs and dataflow stay raw; nil without a set | `result_redaction.go` |
| `SecretResolver` port (one method) for resolving a `secrets.Ref` to a `secrets.Value`, and the optional `SecretReceiver` executor capability | `secret_resolver.go`, `secret_receiver.go` |
| Delivery (C4.4): `ExecutionObservation.SecretEnv` is read from `runMachine.grants` by `secretEnvFor` in `invoke`, only for the assigned node and only when the invoked node type equals the assigned one, so a loop's embedded Gate (same node ID, type `gate`) never receives values | `secret_grants.go` |
| Workspace scan (C4.7b, F3.8 requirement 13): `WorkspaceScanner`/`ScanWindow` ports, one window per node run (for a secret grant or a `paths.write` that audit mode records) opened before the first attempt and scanned after the last, in the worker (`runMachine.scanned` wraps `cycle` in `batch.go`); the Check Result is built in the worker, emitted by `recordWorkspaceScan` at the start of `recordResult` (after `recordPolicyBlock`, before `workspace_integrated`) and carries no `attempt_id`. The execution policy (F3.9a T6b, ADR-0086) derives `policy_violation` from the same window: a red check is permission `secrets`/`secret_in_workspace`, a window that could not be read is `scan_unobserved`, and stray writes of an audit node whose `paths.write` is detected (Shell, shared Agent) or contained (isolated Agent) are `out_of_scope_write`. Audit records them and changes nothing; enforce blocks the node (`secrets` and `scan_unobserved`) with the red `execution_policy` Check Result and failure kind `policy_blocked`. Paths are redacted before recording; `attemptWillRetry` mirrors the red-check retry rule of `accept_attempt.go`; both take "was this the last attempt" from `endsLoop` in `tiers.go`, the worker on a snapshot (`batchState.forecast`) | `secret_scan.go`, `secret_scan_check.go`, `policy_workspace.go`, `policy_unobserved.go` |
| Search of what an interrupted node run left (ADR-0029 amendment 2026-12-31): a resume asks `WorkspaceScanner.SearchWorkTree` for each retried, shared node with a grant as the last check before `run_resumed` (`resume.go` `execute`); enforce returns `resume.RefuseRetries` (`E_RESUME_SECRET_SEARCH`, nothing written), audit merges the findings into the node run's one check (`finishScan`). In enforce mode the node's window opens before the search: `lookAgain` (`schedule.go` `execute`, inside the run limit) reads what changed since, and a hit blocks the node as it would start (`batch.go` `startReady`) | `secret_left.go` |
| Isolated Agent `paths.write` in enforce mode (F3.9a T7): `WorkspaceManager.Delivered` after each attempt (before the Gate), after every Gate verdict and after a red baseline (`checkContained`, on the worker; not for an abandoned executor or an isolation error), and `IntegrationUnit.Rules` for the authoritative refusal inside `Integrate`, which withdraws the outputs already accepted. A block found after the process ran is the reported failure even beside the attempt's own error (`blockedResult`). A check that cannot read the worktree accepts nothing (`E_WORKSPACE_CHECK`). `Delivered` is a required port method, so that no wrapper can drop it silently | `policy_contained.go`, `loop.go`, `isolation.go` |
| Launcher enforcement (F3.9a T6a): `launchPlans` derives the enforced (`applied`) and recorded (audit) `shell`/`commands` rules of each Shell node and of each node with a `test_command` Gate in the policy preflight (the Gate of an Agent node is record-only: `gateRecordPlan`); `checkLaunchDelivery` fails an enforce run whose executor does not declare `LaunchEnforcer` for the node type, or for `gate` when the node has a `test_command` Gate, or is not an `ObservedExecutor`; `invoke` hands `ExecutionObservation.Launch` to the executor of the Shell command and of the Gate, in each attempt and in the baseline run; an enforced refusal (`LaunchViolation`) becomes `completedNode.blocked` in the worker and `recordPolicyBlock` emits `policy_violation` (`blocked`) and the red `execution_policy` Check Result at the start of acceptance, then the node fails as `policy_blocked` (no retry: a refused producer or Gate command ends the loop at once); an audit refusal is emitted at once as `recorded` and changes nothing | `policy_launch.go`, `policy_violation.go` |
| Output check of an Agent node that holds a secret (F3.8 requirement 21, ADR-0101): each successful attempt, in the worker, before the loop's Gate and acceptance; a hit is `agent_output_holds_secret`, names only | `secret_output.go`, called from `loop.go` |
| Secret preflight (F3.8, ADR-0029): resolves only assigned secrets, once per reference, judges values, builds the run redaction template and `grants`; runs after graph validation and before `unitScopes`/`run_started`; a graph without assignments returns at once | `secret_preflight.go`, called from `preflight.go` |
| Opt-in recorded run values (ADR-0023) | `values.go`, called from `preflight.go` and `accept.go` |
| Resumable runs (F3.3 T1, ADR-0070): `AcceptedValues` port, `value_ref`, and the stop after a persist error | `resumable.go`, called from `accept.go`, `batch.go` and `scheduler.go` |
| Resume entry (F3.3 T4b-1): `Resume` and `Resumption`, restoring a run's state from its log, isolated units (source and base check, ref reset, worktree discard, `ResumeWorkspaces`) in `resume_isolation.go` (T6); a finishing plan in `resume_finish.go`; waiting human nodes (they join the next batch in their recorded node run, `runMachine.waiting`) and the decisions of the plan in `resume_human.go` (T5). `tarmind runs resume` calls it; `serve` has no route for it | `resume.go`, `resume_finish.go`, `resume_human.go`, `resume_isolation.go`; the loop shared with `Run` in `schedule.go` |
| Suspension by a hangup (ADR-0091): `run_interrupted` instead of the run cancel, no end for a stopped node, no `run_finished` | `suspend.go`, called wherever a started node would become cancelled or something new would start |
| Opt-in attempt diff capture port, budget and emission (ADR-0026) | `attemptdiff.go`, called from `preflight.go`, `loop.go` and `accept_attempt.go` |
| Opt-in worktree isolation (ADR-0024): port, preflight, lifecycle, integration, release | `isolation.go`, called from `preflight.go`, `batch.go`, `accept.go`, `scheduler.go` (`finish`) |
| Directories of isolated nodes (ADR-0024 amendment, #404): the Agent root or Shell `cwd` and every embedded Gate directory, resolved in preflight and moved into the worktree | `isolation_node.go` |
| Check that the mapped directories of an isolated node were not replaced (#425), before each attempt, the Gate, the snapshot and the secret scan, through `Workspace.CheckDirectory` | `isolation_replaced.go`, called from `loop.go`, `isolation.go`, `secret_scan.go` |
| Isolated Shell units (F3.1c, ADR-0041): the optional `WorkspaceDirectories` capability of the manager (also needed by an Agent whose Gate names a directory), source repository from `cwd` | `isolation_shell.go` |
| Views of upstream units (F3.1b, ADR-0077): the `WorkspaceViews` port, who may ask, the upstream set, the view commit built before the worktree, the ephemeral worktree of a Gate or Shell and its release | `view.go`, `view_node.go`, `isolation_release.go` |
| Source checkout guard for isolated runs (`source_workspace_changed`) | `source_guard.go` |

## Preserve these contracts

- Keep validation and capability checks in preflight before `newRunMachine`
  emits `run_started`. A normal preflight failure has no run identity or
  execution events.
- The coordinator owns node/run state, retry state and accepted outputs.
  Workers return `completedNode` observations. After every worker of a round was
  started, `recordRound` records each result whole when it arrives, while siblings
  run (ADR-0106). So nothing it does may assume that the round has ended, and every
  field that a worker reads too needs a check with `-race`. A result that would be
  integrated (`wouldIntegrate`) is held until every started isolated unit of the
  round with a lower ID has returned; a new way for a unit to end without
  integration must be known there. Retries start, and worktrees are released, after
  the last result of the round, in node-ID order; a later batch cannot start
  early. Preserve lowest-ID failure selection and the established precedence
  of unrelated failures over concurrent cancellation.
- For loop producers, only a valid green check publishes candidate outputs.
  A valid red check retries only that node within its budget; exhausted loops
  need intervention. Enrolled units accept once and return detached values.
  Git-observed scope checks detect changes after execution; neither acceptance
  nor scope checking freezes or isolates files in a shared workspace.
- A loop with `baseline` runs its Gate once before attempt 1, without an attempt,
  a unit attempt or a tier. Only a red classification offers the node attempt 1. The
  coordinator emits `baseline_check` before the node's terminal event; an operational
  error has none but a code on `node_finished` (`E_BASELINE_CHECK_*`), a cancellation
  neither. Files the check leaves stay: they precede the snapshots of attempt 1.
  A `golden_patch` adds a run of the Gate in a worktree of its own after a red baseline;
  that worktree is removed on every path before the worker returns. The one `baseline_check`
  is recorded after the proof, with its `golden` result when it gave an answer (schema 28);
  without one the red baseline is recorded alone.
- For a valid enrolled attempt, preserve the relative order `gate_check` ->
  `return_envelope` -> `attempt_finished`. Operational errors must not invent
  an envelope. Lifecycle facts accompany state transitions; bounded worker
  logs/progress and human approval facts also use the event collector. Keep
  secrets and raw error text out of events.
- `Options.RecordValues` is off by default; when off, no `value_recorded`
  fact exists. When on, supplied graph inputs are recorded directly after
  `run_started` and each accepted output port directly before the node's
  succeeded transition, never for failed, skipped, cancelled or rejected
  work. A node input bound through a `select` (F2.3b, schema 16) is recorded
  on the consumer's node run, after its inputs resolve and before `node_ready`. Redact the whole text with the configured redactor before cutting,
  hash the redacted text, cut at a rune boundary and charge the per-run
  budget on the coordinator only.
- `Options.AcceptedValues` is nil by default and requires `Persist`. When set, each
  accepted output is stored before the succeeded transition and `node_finished`
  carries `value_ref`; a value that cannot be stored has no entry and changes no
  outcome. After a persist error (`logLost`) nothing new starts: a ready node stays
  unstarted, a running node whose start or next attempt is not in the log fails
  with `E_EVENT_LOG_LOST`, and running siblings finish. Any new path that starts
  work needs that check after the event that announces it.
- A hangup (`run.IsHangup`) suspends a run with `AcceptedValues` (ADR-0091). Only `stopNode` may cancel a started node
  while the run executes, and only `unlessSuspended` may record a new ready node, node run or attempt: both check the
  hangup under `cancelMu`, so nothing new follows `run_interrupted`. Such a run ends through `endSuspended`, which
  stops live delivery (`Collector.Stop`) and releases no worktree of an unfinished node. `asStopped` decides which
  results of that stop are stopped nodes: a call that failed while it was being stopped (`interrupted`) and a success
  whose workspace nobody scanned (`unscanned`), but never a finding (`hasFinding`): a policy block, a secret included,
  or a change of Git control files that the guard observed (`run.GitControlChange` in the error chain).
- `Resume` appends nothing until `resume.Check` accepts the log and plan (it also
  refuses to rerun a node that an enforced policy had blocked), and
  `run_resumed` is its first event. Kept nodes are never executed. What a live run
  builds up from events must be restored in `resume.go`: node states and outputs,
  the blast-radius facts of accepted node runs (`blastradius.go`, the policy
  records in `blastradius_policy.go`), those of abandoned ones beside
  them (`blastradius_inherited.go`: they only raise the level, F3.3-Q14),
  the per-run budgets and the graph inputs' `value_recorded` a cut log lacks. A new
  piece of run state that later nodes read needs a restore there and a test.
- After `run_resumed` and before any node starts, a resume resets the integration
  ref and then discards the worktrees of retried nodes; a failed reset returns
  `ResumeStoppedError` and records no end. Ref names come from run and node IDs,
  never from the log, and a worktree is removed only through `Adopt` and
  `Release`.
- `Options.AttemptDiffs` is nil by default: no snapshot, Git call, file or
  `attempt_diff` event exists. When set, the session opens last in preflight (a
  failure is a `PreflightError` before `run_started`) and `Run` closes it on
  every exit path. Workers snapshot around a loop Agent producer only when it
  returned without error and the context is live; the previous attempt's after
  snapshot is the next before snapshot. The coordinator emits the file events
  and then the summary between `node_evidence` and `attempt_finished`, charging
  the run budget there. Capture failures become a summary-only result with a
  diagnostic code and never change an outcome, verdict, retry or acceptance.
- `isolation: worktree` (ADR-0024) is opt-in and valid only on an enrolled loop
  Agent or loop Shell; everything is validated in preflight before `run_started`, including a
  single source repository per run. The coordinator alone creates worktrees
  (before the first attempt, serially), snapshots and integrates accepted units
  in sorted node order within a round after the unit's values are frozen and before the
  succeeded transition, and releases worktrees of terminal nodes after every
  round (`releaseIsolated` in `runBatch`), with a final sweep in
  `finish` before `run_finished` for the rest (plan: terminal states plus a
  sweep). Workers receive a deep-copied node whose Agent and Gate
  workspace is the worktree (a Shell `cwd` and the Gate directories of either
  type are those preflight mapped into it: symlinks resolved first, part of the
  base commit, never compared as path text); the graph and semantic version are never changed.
  A conflict fails the node as `needs_intervention` (outputs stay recorded,
  nothing is rerun); snapshot, integrate and create failures are `executor`
  failures with fixed diagnostic codes and no raw Git text. A replaced directory
  is the `executor` failure `E_WORKSPACE_REPLACED`: never a verdict, never retried.
  It also wraps an ordinary producer failure, but never replaces a cancellation,
  timeout or abandonment.
  Any new step that runs a process or Git in a worktree needs that check first.
  Release uses a
  context detached from cancellation but bounded by `Options.CleanupTimeout`
  (default 30s; a timeout reports `cleanup_failed` / `remove_timeout`, a mount in
  the worktree `mount_check_failed`; the manager's `CleanupAdvice`, also for a
  replaced root, stays in the run result) and never changes run status. Isolated
  nodes get a synthetic, never-conflicting scheduling identity. A manager that
  needs the node of its `Create` and `Integrate` calls also implements
  `NodeWorkspaces` (ADR-0083); call those two through `isolationPlan.managerFor`.
  Production
  `runtime` reaches Git only through `WorkspaceManager`; it must not import
  `internal/worktree`. The source guard (`captureSourceGuard` in preflight,
  `reportSourceChanges` in `finish`, both in `source_guard.go`) uses `gitstate` directly, is bounded,
  emits `source_workspace_changed` (or `indeterminate`) and never fails the run.
- Production `runtime` imports `graph`, `events` and `gitstate` and defines
  small consumer-owned executor interfaces. Put concrete Agent, Gate, Shell,
  API and store behavior in their owning packages; do not import them into
  production `runtime`. External `runtime_test` integration tests may compose
  concrete packages such as `agent` and `gate`.

Before changing a contract, read its feature spec and ADR:

- Scheduling/events: `docs/features/F0.4-dag-scheduler.md`,
  `docs/adr/0004-in-memory-scheduler-contract.md`,
  `docs/adr/0006-event-model-contract.md`.
- Correction/units: `docs/features/F1.6-correction-loop.md`,
  `docs/features/F1.6a-shell-loop.md`,
  `docs/features/F1.7-return-envelope-scoped-retry.md`,
  `docs/adr/0014-bounded-node-correction-loop.md`,
  `docs/adr/0015-return-envelope-and-unit-acceptance.md`,
  `docs/adr/0018-shell-node-correction-loop.md`.
- Scope/human: `docs/features/F1.8-changed-files-scope-check.md`,
  `docs/features/F2.10-human-node.md`,
  `docs/adr/0016-changed-files-scope-check.md`,
  `docs/adr/0017-human-node-and-local-approval.md`.

## Choose regression tests

- Scheduling, failure and cancellation: `scheduler_test.go`, `state_test.go`,
  `events_test.go`.
- Loops, Gates and units: `loop_test.go`, `gate_test.go`,
  `unit_integration_test.go`, `unit_registry_test.go`.
- Broken attempt check: `check_broken_test.go`.
- Check baseline: `check_baseline_test.go`, `check_baseline_isolation_test.go`; golden proof: `golden_test.go`.
- Human decisions, workspace scope and observations: `human_test.go`,
  `workspace_test.go`, `changed_scope_integration_test.go`,
  `observation_test.go`, `progress_test.go`.
- Resumable runs: `resumable_test.go` fails the log at every event in turn;
  `resumable_scan_test.go` does so for a loop with an open scan window.
- Recording at the end of a node (ADR-0106): `round_record_test.go`, `record_internal_test.go` (the turns); crashes at
  every event `round_crash_test.go`; stops `round_stop_test.go`; rules over several nodes `round_finding_test.go`. Wait
  for an event in the log (`failingLog.await`), never for the end of a process.
- Recorded values: `values_test.go`, `values_loop_test.go`.
- Views: `view_integration_test.go`, `view_preflight_test.go`, `view_secret_test.go` (real repositories and Shell).
- Worktree isolation: `isolation_test.go` (fake `WorkspaceManager` in
  `isolation_fake_test.go`) for preflight, scheduling, lifecycle, events,
  retention and result; `isolation_git_test.go` composes `internal/worktree`
  over temporary repositories for source-untouched, scoped retry, determinism,
  conflict and scope-gate behavior; `isolation_shell_test.go` runs real Shell
  units over the same composition; `isolation_gate_dir_test.go` covers the Gate
  directories of isolated Agents; `isolation_replaced_test.go` directories replaced
  during a run.

Run `go test ./internal/runtime/...` before the repository gate. For changes
to concurrency, cancellation or observer callbacks, also run
`go test -race ./internal/runtime/...`. Keep tests based on explicit barriers
or channels rather than timing sleeps. Update this guide in the same PR when a
named owner or contract changes.
