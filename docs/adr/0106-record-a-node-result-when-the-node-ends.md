# ADR-0106 - A node's result is recorded when the node ends, not when its batch ends

**Status:** proposed
**Date:** 2026-12-31
**Feature:** F3.3 (#712, F3.3-Q16; the owner ticked D1 = A: "when the node ends; finished work survives a crash")
**Amends when accepted:** [ADR-0004](0004-in-memory-scheduler-contract.md) (commit order of a batch),
[ADR-0024](0024-workspace-isolation-with-git-worktrees.md) decision 3 (when a unit is integrated, not in which order)
**Builds on:** [ADR-0015](0015-return-envelope-and-unit-acceptance.md), [ADR-0017](0017-human-node-and-local-approval.md),
[ADR-0027](0027-durable-run-state.md), [ADR-0070](0070-resume-and-recovery-semantics.md),
[ADR-0091](0091-hangup-interrupts-a-resumable-run.md)

**Open for the owner:** two questions, see "Questions for the owner". (1) Decision 2 keeps the integration order, so one
case stays uncertain after a crash: a finished isolated unit whose turn to be integrated has not come. (2) A crash after a
recorded failure leaves a run that can only be finished as failed. Assumed: option A in both, not confirmed by the owner.

## Context

The scheduler starts up to `max_concurrency` ready nodes together (a batch). A batch runs in **rounds**: every node of
the round works once, then the red loop nodes get their next attempt in the next round. The coordinator waits for all
workers of a round (`runBatchWorkers`, `internal/runtime/batch.go`), sorts their results by node ID and only then
records them (`acceptBatchResults`, `accept.go`). So a node that ended after a minute, beside one that works for an hour
or a human node that waits overnight, has no `node_finished` for that time. After a crash it is uncertain, and `--retry`
does its work again (F3.3 FR3, "Known limit"; `TestNodesThatEndedBesideARunningOneAreUncertain`).

Facts of the code that shape the answer:

- Only the coordinator changes node states, outputs, refs and budgets. Workers return a `completedNode` and touch none.
- A node becomes ready only after its producers succeeded, so two nodes of one batch never depend on each other.
- `resume` classifies each node from its own events. A log in which some nodes of a batch have an end and others do not
  exists today: after a hangup, and after a crash between two results of one batch.
- Integration of isolated units is a chain: each unit is merged onto the tip that the one before left. The order decides
  the commit IDs and, for units that change the same lines, which of them fails with a conflict.

## Decision

**Scheduling stays as it is; only the moment of recording changes.** The coordinator records a result when it receives it
from the worker. Batches, rounds, starts, retries and the concurrency limit do not change.

### 1. Order of events

| Facts | Order | Changes? |
|---|---|---|
| `node_started`, `workspace_prepared`, first `attempt_started` of a round | node ID, all before the first result of the round is recorded | no |
| Result of one node (policy and scan facts, `gate_check`, `return_envelope`, `node_evidence`, `attempt_diff`, `attempt_finished`, `workspace_integrated`, `value_recorded`, `node_finished`) | the same order inside the node; no result of another node in between | policy and scan facts of all nodes no longer come first |
| Results of different nodes of a round | the order in which the coordinator receives them, except held units (decision 2) | **yes**, was node ID |
| Next attempts (`attempt_started`) | node ID, after the last result of the round | no |
| `workspace_released` | node ID, after the last result of the round | no |
| Logs, progress, approval facts | when they happen, between all of the above | no |

A red attempt is recorded at once as well; its next attempt still waits for the round.

**What stays deterministic** for the same graph and the same outcome of each node:

- which nodes start, in which batches and order; the state, outputs, attempts and failure kind of every node;
- the run status, exit code, graph outputs and the run's failure, which is still that of the lowest failed node ID
  (`takeFailure` reads it after the round);
- the order of `Result.Nodes` and of the graph outputs, the integration order, refs, conflicts and views;
- the events of each node and their order within the node.

**What depends on timing:** the sequence numbers and the order between nodes of one round, in the log and in
`Result.Transitions`. Both already interleave by time for logs and approvals. Two budgets are charged in recording order
(`value_recorded` in `values.go`, `attempt_diff` in `attemptdiff.go`): in a run that exceeds one, which node's text is
cut can now differ between two runs. The bounds and the omitted counts hold.

The Phase 0 exit criterion asks for "a reconstructable event stream" and "a deterministic result". Both hold: the result
is the list above, and the stream has one sequence. It never promised the same sequence for two runs.

**Tests that rely on today's order.** Each one was seen to fail in one of the modes of the experiment below, except the
last, which passes by chance ("A test trap"):

| Test (`internal/runtime`, or as named) | Relies on | Becomes |
|---|---|---|
| `TestRunResultsAndTransitionsAreStable` | same order of `Transitions` in 20 runs | compares everything else as today, and transitions per node |
| `TestAcceptedOutputsAreKeptBeforeTheirNodeFinishes` | values kept in ID order | each value before the end of its own node |
| `TestNodeDurationIsTheNodesOwnTime` | the end is stamped after the batch | the end is stamped when the node ends |
| `TestResumeRunsIndependentNodesConcurrently` | `c` uncertain when the log is cut at the end of `a` | executor ends `a` before `c` |
| `TestUnitsBarrierScopedRetryAndExhaustion` | accepted siblings recorded before the red one | asserts one acceptance and no rerun, not the order |
| `TestHangupLeavesTheStoppedNodeUncertainAndTheRunOpen`, `TestFailureBeforeTheStopStillEndsTheRun`, `TestLogFailureDuringTheStop` | a node that ended before the hangup is recorded after `run_interrupted` | recorded before it; cases for both orders |
| `TestHangupBesideAFailedNodeEndsTheRunAsFailed` (`cmd/tarmind`) | the failed node is recorded after `run_interrupted` | recorded before it |
| `TestIsolationCancellationReleasesAfterProcessEnds`, `TestGitHelpersOfTwoIsolatedNodesCarryTheirOwnNodeID` (`cmd/tarmind`) | no worktree is removed before the round has ended | unchanged; decision 1 keeps it |
| `TestIsolationIntegratesInSortedNodeOrderWhateverFinishesFirst`, `TestIsolationConflictNeedsInterventionKeepsAcceptedValues`, `TestIsolationResultReportsRefsCommitsAndRetainedPaths`, `TestShellIsolationParallelProducersWriteTheSameFileWithoutARace` | integration in ID order | unchanged; decision 2 keeps them |
| `TestNodesThatEndedBesideARunningOneAreUncertain` (`cmd/tarmind`) | the limit itself | replaced (plan, T3) |

`TestIsolationIntegrationDeterministic` (20 runs) and `TestRunChoosesLowestNodeIDWhenConcurrentNodesFail` pass
unchanged. The goldens in `cmd/tarmind/testdata/golden` hold chains without two nodes in a batch and do not change.

### 2. Integration order, and what may start

**Isolated units are integrated in today's order.** A result that would integrate waits for its **turn**: until every
isolated unit of the same round with a lower node ID has returned its result. Then it is recorded as a whole. A result
that will not integrate (red, failed, stopped, blocked by the policy or by its scan) is recorded at once and
gives up its turn. A unit that fails while it is being prepared (its worktree, its attempt ID; `runBatchWorkers`) has no
worker and never returns a result, so it gives up its turn too: only units whose worker was started are waited for.
Nodes without isolation never wait. The sequence of `Integrate` calls is therefore the one of today, call by call.

Reason: with completion order, timing decided which of two conflicting units fails (four tests failed in the experiment,
one with `a` instead of `b` as the failed node). That breaks "deterministic result" and ADR-0024.

A waiting unit has nothing in the log, not even its attempt, so a crash leaves it uncertain, as today.

**A downstream node does not start before the batch ends.** Nothing in the code needs the change, and it would alter the
composition of later batches, the slot that a waiting human node holds (ADR-0017 defers it), the workspace conflicts that
`nextBatch` checks inside one batch, and views, which are built between batches (`prepareIsolated`). It is a separate
decision about throughput, not about recovery.

**Worktrees are released after the round**, as today. Releasing at the end of the node would remove a worktree while
sibling agents still work. After a crash the worktree of a kept unit can therefore be left on disk. Its content is on
the unit ref; resume already warns `worktree_left`, and `runs worktrees` (ADR-0095) removes it once the run has ended.

### 3. Rules that look at the whole batch today

| Rule | Code | With this ADR |
|---|---|---|
| Fail-fast | `runBatch`, `endAfterBatch` (`schedule.go`) | Unchanged while the run lives: siblings finish, nothing new starts. The failure is in the log at once. **A crash after it** lets resume only finish the run `failed` (F3.3-Q9); today both nodes are uncertain and could be retried. That is what the live run would have done. |
| Cancel, run limit | `asStopped`, `wasStopped` (`suspend.go`) | They judge a result against the state of the run when it is recorded. A node that ended before the cancel now counts as ended: its red attempt says `rejected`, not `cancelled`, and its unit is integrated, where today the integration was cut. Its end comes before `cancel_requested`. A retry that waited is cancelled as today. |
| Hangup (ADR-0091 decision 3) | `suspending`, `unlessSuspended` | The table of ADR-0091 stays true. A result recorded before the hangup precedes `run_interrupted`; one received later follows it. A unit that waits for its turn at the hangup is "accepted but not integrated": uncertain. |
| Withdrawn acceptance | `refuseIntegration` (`policy_contained.go`) | It happens inside the recording of one node, before its `node_finished`. No other node can have read the values, because nothing starts before the batch ends. |
| Policy blocks and scan results | `recordPolicyBlocks`, `recordWorkspaceScans` | They loop over a list of results; the list has one element now. A block is durable as soon as the node ends. After a crash the run is finished `failed` instead of being refused or retried. |
| Secret scan windows in a shared workspace | `scanned` (`secret_scan.go`) | Opened and read by the worker, before the result is returned. What a window sees does not change, and neither does its attribution to neighbours. Today, too, an accepted node is not withdrawn when a neighbour is blocked later. |
| Blast radius | `blastRadius` (`blastradius.go`) | It covers only nodes upstream of the human node. Those ended in earlier batches. A sibling in the same batch is never covered. |
| Leftovers of a retry (F3.3-Q14) | `RetryLeftovers` (`internal/domain/resume`) | It asks which node run was accepted **after** a red check. The log order is now the real order. A sibling that is uncertain today can now be an accepted one, so its paths are protected as accepted work. |
| Lost log | `logLost`, `endUnlogged` (`resumable.go`) | Checked for each result, as now. Integrations are still serial and each is logged before the next, so a resume still undoes at most one (F3.3 FR6). |

### 4. Old logs, resume and readers

- **No event schema change.** No type, field or value is new. Only the order between nodes changes.
- **A run written by an older build** is classified as before: its nodes without an end are uncertain.
- **An older build reading a new log** finds shapes it already knows (see Context) and may resume it.
- **The desktop reducer** applies events by node ID and needs no change for states. The timeline does: it draws "waiting"
  from the gap between an attempt's own end and the moment it was recorded (`desktop/src/timelineSegments.ts`). In new
  logs a red attempt is recorded at once, so its wait for the round lies between `attempt_finished` and the next
  `attempt_started`. Without a change that part is drawn as running. Old logs keep today's rule.
- `node_finished.duration_ms` keeps its meaning (#511). Its timestamp now lies close to the end of the work.
- The time a resume counts as used (F3.3 FR2) is measured to the last event, so it gets closer to the truth.

### 5. Persistence cost

The number of events, value files and fsyncs is the same; they are spread over the round instead of bunched at its end.
In the experiment one node end of a resumable run took about 36 ms on the test machine (a value file and
`node_finished`). `Collector.Append` holds its lock during the fsync, so a line that a sibling prints can wait for it, as
it can today beside `node_started`. Integration and Git run on the coordinator without that lock. Results that arrive
during an integration wait for it, and results that arrive while the round is still being started (worktrees are created
one by one) wait until all its nodes have started.

A gap remains between the end of the process and the durable `node_finished`. A crash in it leaves the node uncertain.

## Questions for the owner

### 1. A finished unit that waits for its turn

What happens to a finished isolated unit that waits for a lower node ID, when the run crashes?

- **A (assumed, conservative):** it is uncertain, as today. Shell, Gate, human and shared-workspace Agent nodes, and
  isolated units whose turn has come, are safe. The spec names the limit.
- **B: integrate in completion order.** All finished work is safe at once, but timing decides which of two conflicting
  units fails, and the commit IDs differ between runs.
- **C: record the finished unit in an event of its own** (its commit and value hashes) and let a resume integrate it.
  Nothing is lost and the order stays. It needs an event schema bump, a new class in ADR-0070 decision 3 and an ADR of its
  own. It can follow A without undoing it.

Parallel Agents that change files usually are isolated units, so this limit matters most for them.

### 2. A crash after a recorded failure

A node fails and its failure is recorded at once. The run crashes while a neighbour still works. Today neither node has an
end, so both are uncertain and `--retry` can run both again. What may a resume do with the recorded failure?

- **A (assumed):** only finish the run as `failed`, the rule of F3.3-Q9. That is how the live run would have ended, but the
  neighbour's work is lost and the chance to retry is gone.
- **B: let `--retry` run the failed node again** when the run crashed before its batch ended. This keeps what is possible
  today, but changes F3.3-Q9 and needs an amendment of ADR-0070.

## Alternatives considered

### Completion order for everything, isolated units included

Pros: the simplest code (no turn), no remaining limit.

Cons: the failed node of a conflict, merge commits and views depend on timing. Observed in the experiment, not a guess.

### An event-driven scheduler without batches

Pros: also starts downstream nodes early; a waiting human node could free its slot.

Cons: changes which nodes run together, workspace conflicts, views and the determinism of starts. Far larger than the
decision that was asked for.

### Keep the batch commit and add an event "the work of the node has ended"

Pros: the order of all present events stays.

Cons: schema bump; resume would have to accept a node (checks, integration, values) that the run never accepted, so the
acceptance rules would exist twice.

### Let each worker record its own result

Pros: no wait behind the coordinator.

Cons: states, budgets, refs and `KeepValue` have one owner by design. Locks would replace it.

### Keep today's behavior (D1 = B)

Rejected by the owner.

## Consequences

### Positive

- After a crash, finished work beside a slower node or a waiting human is kept, with the limit above.
- A failure or a policy block is durable when it happens. The live view and the log show an end when it happens.
- Rules that ask "what came first" read the real order.

### Negative / trade-offs

- Logs of two equal runs differ in the order between nodes of a round. Tools that compare whole logs must compare per node.
- A crash after a recorded failure can no longer be turned into a retry (question 2).
- The coordinator records while workers run, so every field that both touch needs a check (`go test -race`).
- F3.3-Q13 (#713) gets more frequent: a node without a stored value can now be kept beside an unfinished one.

## Compatibility and migration

Graphs, value files, the launch manifest, the event schema, the API and the CLI are unchanged. There is no switch: two
recording orders would double the crash matrix. ADR-0004 and ADR-0024 get a dated amendment when this ADR is accepted.

## Validation

**The experiment** (a throwaway change of `batch.go` and `schedule.go`, not committed; Linux only) ran the existing tests
in four modes:

| Mode | Result |
|---|---|
| Today's barrier | `internal/runtime` passes |
| Completion order for everything | the four integration tests of decision 1 fail as well |
| Turns, worktree released at the end of the node | those four pass; the two release tests of decision 1 fail |
| **As decided:** turns, release after the round | only tests that assert the old order or moment fail, all listed in decision 1; no data race in three `-race` runs of `internal/runtime` |

- **Crash at every event** of a run whose four nodes end in the order c, a, d, b: each of the 13 cuts resumes to
  `succeeded`, every node with an end is kept, and only nodes without one run again.
- **Riskiest assumption:** integrating a unit beside a working agent does not trip the Git guard of that agent. Guards on
  the sibling's worktree and on the source checkout saw no change in 100 runs with `-race`, in the harder mode that also
  removed the worktree meanwhile.
- **A test trap:** the pin test in `cmd/tarmind` still passed with the change. It waits for the process record, which says
  "ended" before `node_finished` is durable, and the kill came first. With a pause before the kill, only the running node
  was uncertain. New tests must wait for the event in the log. The other users of `awaitEnded` need the same look.

## Plan

Each step is one pull request that passes the checks alone. T1 changes no behavior.

| Step | Content | Tests |
|---|---|---|
| T1 | Split `acceptBatchResults` into one function per result and `runBatchWorkers` into start and collect. Still called after the round. | existing suite unchanged |
| T2 | Record at the end of the node, with the turn of decision 2; release and retries stay after the round. Adapt the tests listed in decision 1 and those that use `awaitEnded`. | `TestResultIsRecordedWhileASiblingRuns`, `TestStartsOfARoundPrecedeItsFirstResult`, `TestRedAttemptIsRecordedAtOnceAndRetriedAfterTheRound`, `TestIsolatedUnitWaitsForItsTurn`, `TestRedUnitGivesUpItsTurn`, `TestUnpreparedUnitGivesUpItsTurn`, `TestResultIsStableWhateverTheOrderOfEnds`, `TestNoWorktreeIsReleasedDuringARound`; all with `-race` |
| T3 | Crash proofs, runtime and command. | `TestCrashAtEveryEventBetweenTwoNodeEnds` (cuts after every event; plain, loop and isolated nodes; the ref is at the kept tip or one merge ahead), `TestNodesThatEndedBesideARunningOneAreKept` (`cmd/tarmind`, `kill -9` after `node_finished` is in the log; replaces the pin test), `TestNodeThatEndedBesideAWaitingHumanIsKept`, `TestUnitWaitingForItsTurnIsUncertainAfterACrash`, `TestLogFailureBetweenTwoNodeEnds` (the log fails at every event) |
| T4 | Stops and findings. | `TestCrashAfterARecordedFailureOnlyFinishesTheRun`, `TestCancelAfterANodeEndedKeepsItsResult`, `TestHangupBetweenTwoNodeEnds`, `TestPolicyBlockIsDurableWhileASiblingRuns`, `TestRefusedIntegrationWithdrawsOnlyItsNode`, `TestScanWindowSeesTheSameNeighborChanges`, `TestLeftoversProtectASiblingAcceptedAfterTheRedCheck`, `TestBlastRadiusIgnoresNodesOfTheSameBatch`, `TestGitGuardIgnoresTheIntegrationOfASibling` |
| T5 | Desktop timeline: the wait before the next attempt in new logs; old logs as today. | vitest `draws the wait of a recorded red attempt`, `keeps the wait of an older log`; Storybook state `InspectorBatchWait` |
| T6 | Documents: F0.4 (commit order), F0.6 (timestamp of `node_finished`), F3.1 requirement 12, F3.3 FR3, `docs/architecture.md`, `internal/runtime/AGENTS.md`, amendments of ADR-0004 and ADR-0024, phase exit note of demo D, the registry; F3.3-Q16 leaves `needs_decision`. | `make roadmap` |

**Where other open work touches this:**

- **#713 (F3.3-Q13, resume without an output value)** changes `internal/domain/resume` and `resume_finish.go`. Its case
  gets more frequent with T2, so it should land before T2. T3 adds a cut where a kept node has no `value_ref`.
- **#737 and #755 (usage of each attempt, ADR-0107)** write their own event from the worker when the call returns, before
  the result is recorded. T1 moves code around it in `batch.go` and `accept.go` only; T2 leaves it before the node's
  `attempt_finished`. The later of the two branches merges. No order rule of either ADR changes.
