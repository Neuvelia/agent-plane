# Architecture

## Purpose

Tarmind is a local-first execution layer and debugger for AI coding agents and deterministic tools.

The architecture separates the shape of work from the local correction of work:

- **Graph**: what units exist, which units depend on which outputs, which units can run concurrently, where results merge, and where execution is gated.
- **Loop**: produce, check, correct, repeat for a single bounded unit until it is accepted or its retry budget is exhausted.

## Product boundaries

Tarmind should integrate existing coding agents rather than replace them.

It should not become:

- a foundation model provider;
- a generic no-code automation product;
- a project management suite;
- a mandatory cloud service;
- a system where every transformation is delegated to an LLM.

## Architectural layers

The diagram below describes conceptual ownership. The current Go packages,
loopback API, run store and desktop client are mapped in
`docs/codebase-map.md`.

```text
+-----------------------------------------------------------+
| Local IDE (desktop/, Electron)                            |
| Graph editor, live execution map, run inspector           |
+-----------------------------+-----------------------------+
                              |
                              v
+-----------------------------------------------------------+
| Execution Engine                                          |
| Graph validation, scheduler, state, loops, gates          |
+-----------------------------+-----------------------------+
                              |
                              v
+-----------------------------------------------------------+
| Local Runner                                              |
| Processes, workspace access, artifacts, secrets, events   |
+-----------------------------+-----------------------------+
                              |
                              v
+-----------------------------------------------------------+
| Execution Adapters                                        |
| Shell, Codex, other agent CLIs, future HTTP/MCP/Docker    |
+-----------------------------+-----------------------------+
                              |
                              v
+-----------------------------------------------------------+
| Local repository / isolated workspace                    |
+-----------------------------------------------------------+

Optional later:

Cloud Control Plane <---- outbound connection ---- Local Runner
```

## Trust boundaries

### Local runtime

The runner can access code, processes, and explicitly granted environment values. It is therefore high-trust infrastructure executing low-trust instructions.

The runtime must assume that graph definitions, agent output, commands, paths, and future remote control messages can be malformed or hostile.

### Cloud control plane

Cloud is optional and should not require repository source to leave the execution environment.

The runner should initiate outbound connections. A user should not need to expose an inbound port on a laptop.

## Execution model

A node has a bounded responsibility and an explicit contract.

```text
NodeInput -> execute -> NodeOutput
```

An edge maps a specific output to a specific input.

```text
planner.outputs.backend_units
            |
            v
backend.inputs.units
```

The runtime should not rely on hidden shared conversational context between nodes.

## Node types

Implemented node types: Shell, Agent, Gate and Human.

Later node types:

- Code
- Splitter
- Merge
- Router
- Subgraph

A node type should exist because it has distinct execution semantics, not because it looks different in the UI.

## Local correction loop

The node-local loop (F1.6 Agent, F1.6a Shell) is:

```text
produce
   |
   v
 check ---- green ----> accepted
   |
  red
   v
correct
   |
   +---------------> produce
```

Requirements:

- deterministic check where possible;
- bounded attempts;
- explicit reason and evidence;
- correction scope;
- attempt history;
- escalation after exhaustion.

## State model

Domain node states (decided 2026-11-26; the architecture plan's
`CHECKING`/`CORRECTING`/`WAITING_FOR_HUMAN` states are not used):

```text
pending -> ready -> running -> succeeded|failed|cancelled
    |         |
    |         +-----> skipped|cancelled
    +---------------> failed|skipped|cancelled
```

Run states are `running`, `succeeded`, `failed` and `cancelled`. Checking,
correction and waiting for a human are phases visible through events
(`attempt_*`, `gate_check`, `approval_requested`/`approval_decided`), not
states. An exhausted loop is node `failed` with failure kind
`needs_intervention`. Presentation statuses such as `retrying`,
`waiting_human` and `interrupted` (a store-derived status, F3.2) are derived
by readers and never written as events.

F0.4 keeps ordered in-memory transition facts. F0.6 adds structured events
and correlation IDs from those same transitions.

## Events

The runtime uses append-oriented execution events so the execution path can be reconstructed.

Minimum early events:

```text
run_started
node_ready
node_started
log_chunk
node_finished
node_terminated
run_finished
```

An unstarted node that fails, skips, or cancels emits `node_terminated` instead
of `node_finished`. Events have a per-run sequence assigned by one in-memory
collector. The sequence, rather than timestamp, is authoritative for order.
Completed runs expose complete lifecycle/evidence plus bounded progress and
omission evidence. F1.3 schema 3 adds normalized public progress and a bounded
live FIFO prefix; an absent reader cannot block scheduling. Retained progress
is limited to 4 MiB encoded event JSON / 4096 items and live delivery to 1 MiB /
1024 items including its in-flight head. Finalization joins the delivery pump
before retaining omissions and run_finished for replay. Lifecycle/evidence and
legacy Shell capture are outside these progress budgets; total memory is not
constant. Durable persist-before-deliver is F3.2 (ADR-0027). See ADR-0011.

F1.4 schema 4 adds a bounded typed `gate_check` fact, retained independently
of progress budgets on green and red before terminal lifecycle. Operational
failures have no verdict. F1.5 emits schema 5 with the full version-1 CheckResult,
including required nonnegative duration_ns, checked-input scope and typed
references. Readers accept every earlier schema; schema 4 Gate facts remain a distinct
legacy payload with no invented metadata. Full results require schema 5.
`events.CheckResults(trace, runID, nodeRunID)` returns detached current results
in sequence order, including red; legacy inspection uses
`events.LegacyGateCheckPayload` from the event payload. Gate facts remain
independent of progress budgets. See ADR-0012 and ADR-0013. Later events include
correction, artifact, and approval events.

The event stream is an observable record of execution, not a container for hidden model reasoning.

F1.6 emits schema 6 and adds retained `attempt_started`, `attempt_input`, and
`attempt_finished` facts for node-local loops. Input summaries contain the
SHA-256 task fingerprint, a redacted bounded intended scope, reference-presence
and omission flags, and previous-result linkage. They omit raw tasks, reference
contents, environment values and private reasoning; they do not promise replay.
Scope summaries retain at most 32 entries, 512 bytes per entry and 1024 total
unescaped bytes; the event payload is bounded to 8192 encoded bytes.
Attempt outcomes are accepted, rejected, needs_intervention, execution_error
or cancelled. Each invocation closes and flushes observers before returning;
callbacks arriving later are discarded. Logs, progress, checks and producer
evidence carry the current AttemptID. Attempt lifecycle and checks are retained
independently of progress limits.

Readers accept every earlier schema. Full CheckResults in schema 5 through 8 remain
available through `events.CheckResults`; `events.AttemptCheckResults` adds a
detached attempt filter and does not invent attempts for older facts. Graph
schema 0 remains additive, nil-loop hashes stay unchanged, and CLI envelope
schema remains 1. Exhausted loops fail with needs_intervention and CLI exit 4.
Cancellation prevents later correction dispatch; unrelated racing failures
retain their error cause. F1.6 adds no workspace isolation, rollback, scope
enforcement, sibling envelopes or recovery. See ADR-0014.

The new untrusted CheckResult feedback is bounded by the existing 32 KiB check
payload limit and is sanitized once before both retention and detached transport.
Original authored Task, allowed paths, and references keep their existing Agent
input contract and are copied without narrowing; total authored input memory and
the full feedback object including authored scope have no new global size cap.
The trace limits above apply only to its observable summary.

## Persistence

A run's durable state is exactly its append-only event log
(`<store>/<run_id>/events.jsonl`, ADR-0019, ADR-0027). No database is used.

- A non-progress event is fsynced before it is delivered to any subscriber, so
  anything a client saw is on disk; live delivery stops at the first persist
  error. Progress and `log_chunk` events are synced with the next lifecycle fact.
- A run is created durably: `graph.yaml` is synced before the log exists, then the
  run and store directories (POSIX).
- A live writer holds an advisory lock on `<run>/run.lock` (`flock`, `LockFileEx`),
  which the operating system drops when the process dies. A log with no terminal
  event is `running` while the lock is held and `interrupted` otherwise; this is
  derived, never recorded, and adds no event.
- `store.json` carries the store format and optional retention. Logs of every
  earlier schema stay readable; a newer schema is listed `unsupported` and never
  modified.
- `<run>/summary.json` is a rebuildable snapshot written at the terminal event so
  `List` does not parse every log. The log always wins. It also holds
  `accepted_tiers`, the tier that accepted each node of a loop with tiers (F1.6b).
- `<run>/processes.jsonl` is the owned-process record (ADR-0083): which processes of
  the run may still be alive if the runner dies. It is never run state, is not
  exported, and is removed at the end of a run that left nothing behind. Every stored
  run of `run` and `serve` writes it for Shell nodes, agent CLIs, command Gates and
  the Git commands of worktree isolation that change something (not on Windows; not
  for read-only Git or the Git commands of `--record-diffs`).
  `runs orphans`, `runs show` and a start-up line of `serve` report what a record
  says about the machine; they signal nothing and change no file. The one
  exception is the explicit `runs orphans RUN_ID --terminate`: under the run lock
  it stops the confirmed groups of a runner that is gone, proving each group again
  before every signal, and appends `resolved` lines. No event is written.
- Retention is explicit: `tarmind runs prune`, and once at `serve` start when
  configured. It never removes an unterminated run.

Larger artifacts are stored beside the log (F3.5: full Shell logs with
`--keep-shell-logs`), a run records the graph snapshot and version it ran (F3.6) and
`runs export` writes a finished run as JSON or CSV (F3.7). Git supplies repository
version context.

## Workspace isolation direction

The progression is:

1. current workspace during the earliest prototype (still the default, and what
   standalone Shell nodes use);
2. Git worktree per unit/node: implemented by F3.1 as opt-in
   `isolation: worktree` on loop Agent units, and by F3.1c on loop Shell units (see "Workspace isolation facts"). F3.1b adds opt-in views (`workspace_view: integrated`) of the integrated
   units a node depends on;
3. process-level restrictions (F3.9, in progress: some launches and changes are
   refused or detected, see "Secret and policy facts"; on Linux, Shell commands and a loop's test command can be held
   to fixed limits, ADR-0094, ADR-0096, ADR-0068; Agent processes are not confined);
4. optional container isolation;
5. ephemeral VM/sandbox for managed execution.

Step 2 is file-level isolation only: a worktree is a different directory, not a
permission boundary, and an agent that writes to an absolute path can still
modify the source checkout. The source guard below detects that; it does not
prevent it.

Do not design Phase 0 APIs in a way that requires every node to share the same mutable working directory forever.

## Cloud separation

The execution engine must not import cloud concerns.

Cloud features are a later layer for:

- remote start;
- long-term history;
- approvals;
- teams;
- scheduling;
- policy;
- analytics;
- managed runners.

The local engine must remain useful without them.

## Static-unit acceptance (F1.7)

Explicit optional `units` enrolls static loop Agent and loop Shell nodes. The coordinator owns
registration, current attempts, ReturnEnvelope v1 derivation and accept-once
runtime port values/provenance. CheckResult → ReturnEnvelope → attempt_finished
are retained schema7 facts; operational errors invent no verdict. Existing
bindings read only accepted values. Rejected units retry within F1.6 budgets;
accepted siblings remain unchanged, including when another unit exhausts.

Unit-mode schedules every Agent's producer plus check as a protected cycle.
Only bounded controlled-environment read-only Git inspection can prove distinct
physical workspaces for concurrent Agent cycles. Shared/nested/aliased or
unknown identities serialize; distinct linked worktrees keep concurrency.
Declared-scope disjointness is insufficient. Potential conflicts are retained
as at most 64 structured details plus an omission count, outside progress limits.
Shell/external writers, concurrent hostile path changes and filesystem rollback
are outside this in-run rule. Accepted runtime values can stay fixed while
shared repository files change; F1.8 and F3.1 own enforcement/isolation.
See ADR-0015. Graph 0 and CLI 1 remain additive; absent units preserves legacy
hashes, large authored scopes and F1.6 scheduling behavior.

## Git-observed scope checking (F1.8)

An opt-in embedded Gate checks the Agent's declared paths against a baseline
captured before its first attempt and retained through retries. A shared
provider-neutral Git helper observes index, worktree, untracked (including
ignored) and deleted paths; old and new rename paths are both evaluated. Provider-reported
files are metadata only. Warn produces a green result with visible violation or
indeterminate evidence; deny produces red for violations and an operational
failure when inspection cannot complete. Schema 8 adds only typed details to
the existing CheckResult; the Return Envelope and correction loop use their
established path. This is post-execution detection, not filesystem isolation.
External writers can still alter the shared workspace. See ADR-0016.

## Cancellation and timeout facts (F3.4)

Event schema 13 (schema 12 is F2.8b's `attempt_diff`) adds two
bounded facts and one optional field. `cancel_requested` carries `scope`
(`run|node`), a closed `reason` (`interrupt|user_cancel|run_timeout|
sibling_failed|node_timeout`) and `source` (`signal|api|deadline|failure`); it is
node-correlated only for node scope. `process_terminated` is node-correlated and
carries `method` (`graceful|forced|already_exited`), `grace_ms`, `elapsed_ms` and a
`leaked` descendant count, never paths, environment or command lines. `reason` is
an optional field of `node_finished`, `node_terminated` and `run_finished`, valid
only on a `cancelled` status or a `timeout` failure. `attempt_finished.outcome`
gains `timeout`. Readers of schemas 1-11 are unchanged. The reason is derived from
a typed `run.CancelCause` read with `run.ReasonOf`, never from error text. The
runtime emits these events (`internal/runtime/timeout.go`, `cancel_request.go`).

## Secret and policy facts (F3.8/F3.9)

Event schema 14 adds two typed, bounded facts, `policy_evaluated` (per node
run: mode, `applied`, scope root, the four permissions with their state, the
assigned secrets by name, provider and variable name, and a redaction-value
count) and `policy_violation` (permission, closed reason, `blocked` or
`recorded` outcome, bounded sorted evidence), plus the Check Result kinds
`execution_policy` and `secret_in_workspace`. Evidence of a `secret_in_workspace`
result may carry an optional `secret_name` (the secret's name, never its value;
rejected on every other kind). No payload can hold a secret
value. The runtime emits `policy_evaluated` once per node run of a graph with a policy or secrets
(F3.9a T4), and `policy_violation` for a Shell launch that the node's `shell`/`commands` policy refuses
(F3.9a T6a): `blocked` in enforce mode, followed by a red `execution_policy` Check Result and failure kind
`policy_blocked`, `recorded` in audit mode with the outcome unchanged. It also emits the
`secret_in_workspace` Check Result, one per granted node run (F3.8 requirement 13, ADR-0029). Over the same
scan window F3.9a T6b adds two policy facts: a red scan result is a `policy_violation` of permission `secrets`
(the fifth value, valid on `policy_violation` only; ADR-0029 amendment), `recorded` in audit mode and `blocked`
in enforce mode, where it fails every grant holder whose window saw the value (isolated nodes are attributed
exactly); and in audit mode a Shell node whose cwd is a Git work tree root records its writes outside
`paths.write` as an `out_of_scope_write` violation. F3.9a T7 records the same for an Agent node, shared or
isolated, in audit mode. In enforce mode an isolated Agent is held by a second path that needs no window: the worker
asks the workspace manager what integration would deliver after each attempt and each Gate verdict, and
`worktree.Manager.Integrate` refuses a unit that changes a path outside its rules, comparing both the unit with the
base commit and the merged tree with the previous tip. Either gives a `blocked` `out_of_scope_write` violation and
`policy_blocked`; the worktree is no sandbox, so a write outside it is not seen. A window that could not be read (event schema 24, ADR-0086) blocks the
node in enforce mode (`scan_unobserved`, a red `execution_policy` Check Result, `policy_blocked`) and is recorded as a
`scan_unobserved` violation in audit mode, while the F3.8 check stays green `secret_scan_unobserved`, which no surface shows as passed (ADR-0029). A window closed
unread after its node ended gives the same violation after `node_finished`, with no red `execution_policy` check and an
unchanged failure kind (#455). In enforce mode preflight already refuses a node that holds a secret where that window
could not open (`policy_unenforceable`, #455).

## Run provenance, test commands and abandoned executors (schema 15)

Event schema 15 (ADR-0044) adds three facts. A reader rejects each of them below
schema 15, so a schema-14 reader reports a newer log as an unsupported schema
instead of failing on an unknown field.

- **`run_started` provenance (F2.9, F3.6).** Optional fields `repo_name`,
  `repo_id`, `repo_branch`, `repo_commit` and `runtime_version`:
  - `repo_name` is a base name, never a path.
  - `repo_id` is a 16-hex-digit hash of the work-tree path, which keeps two
    repositories with the same name apart.
  - Collection is best effort and bounded at 2 seconds before `run_started`.
- **Gate check kind `test_command` (F1.4b, ADR-0042).** Valid only in a loop.
  Graph validation and the Gate executor both refuse it standalone. Exit 126 or
  127 after an attempt fails the node as `check_broken` with no further attempt
  (ADR-0042, amendment 2026-12-30).
- **`executor_abandoned` (F3.4).** Emitted when an executor ignored a typed
  cancellation past the abandon bound. It precedes the node's terminal event.
  Schema 17 (ADR-0061) allows every cancel reason; schema 15 allowed only the
  two timeouts, and readers reject the new reasons below 17.
- **`artifact_recorded` (F3.5, schema 18, ADR-0074).** Metadata of one stored
  run artifact (id, type, media type, size, hash, stream, truncation,
  redaction flag, optional `write_failed`), never content. Readers reject it
  below 18. The Shell producer behind `--keep-shell-logs` on `run` and `serve` (T3) emits it per
  Shell attempt and stream after the final redactor flush and before the node's
  terminal event; the producer is the envelope as on `log_chunk`. A
  `test_command` check behind `--keep-check-output` emits it with type
  `test_output` (F3.5a, ADR-0099).
- **`run_started.max_concurrency` (#209 slice B, schema 19, ADR-0064).** The
  effective per-run bound on concurrently running nodes: the `run` or `serve`
  `--max-concurrency` flag, or a lower value from `POST /runs`. Readers reject
  it below 19; it is at least 1 when present.
- **`approval_requested.blast_radius` (F3.9d T3, schema 20, ADR-0078).** The
  advisory level (L1-L3) and up to 8 reasons the engine computed for the
  approval request from recorded facts of the nodes the Human node covers
  (`internal/domain/blastradius`, called from `internal/runtime/human.go`).
  `run.ApprovalRequest` and `GET /approvals` carry it. Readers reject it below
  20; a request without it was not computed.
- **Resume facts (F3.3 T2, schema 21, ADR-0070).** `run_resumed` (runtime
  version and the kept / pending / uncertain / retried / waiting node IDs;
  the classes kept, pending, uncertain and waiting are disjoint and retried
  is a subset of uncertain),
  and the optional `node_finished.value_ref` (output port to the SHA-256 of its
  private value file, never a value). Readers reject them below 21.
  `run_resumed` is appended only by `runtime.Resume` (F3.3 T4b-1), which `runs
  resume` (T4b-2) and `POST /runs/{id}/resume` (T9) call.
  `value_ref` is emitted only by a run started with `--resumable` (T1), whose
  directory also holds `values/<sha256>.json` (graph inputs and accepted outputs,
  complete and not redacted) and the launch manifest `resume.json`, all 0600 and
  never exported. Such a run starts no node and no attempt after a persist error,
  so its log never lacks work that ran. An uncertain node
  without `--retry` adds no fact: resume refuses with
  `E_RESUME_UNCERTAIN_NODES` before any append and the run stays `interrupted`
  (ADR-0070, amendment 2026-12-22). The exception is a resume that only finishes
  the run (a failed node, a recorded run cancel, a used-up run limit, or a graph
  output that reads a succeeded node without a `value_ref` entry, also while other
  nodes are unfinished, F3.3-Q13): it starts no node and needs no
  `--retry` (amendment 2026-12-23).
- **Runtime resume (F3.3 T4b-1).** `runtime.Resume` shares the run loop with
  `Run`. It takes the recorded log, the `resume.Plan` and the typed values from
  its caller and does no store I/O. It restores what a live run holds in memory
  from the log (node states and outputs, blast-radius facts, per-run budgets),
  never executes a kept node and arms the remaining run limit, which
  `resume.Check` ties to the limit of its options. Blast-radius facts of abandoned
  node runs are inherited beside those of accepted ones (F3.3-Q14); before the
  plan, `gitstate.Leftovers` compares what their red scope checks name with the
  baseline commit, read-only. A waiting human node continues its node run on the recorded request, and
  decisions given with the resume answer their nodes before the caller's provider
  is asked (T5). Its caller appends through
  `Reopening.DeferredWriter`, so the log is unchanged until `run_resumed`.
- **`runs resume` (F3.3 T4b-2).** The command holds the run lock while it reads
  the process record, the manifest, the re-read graph and the needed value
  files, treats the manifest as untrusted, and enters the recorded workspace
  directory. It shares composition, exit codes and output with `run`. Linux and
  macOS only (ADR-0083 decision 8).
- **Isolated nodes at resume (F3.3 T6).** `worktree.ReadRefs` gives the planner
  the integration and unit refs, read-only. The resume keeps the recorded source
  repository and base commit; after `run_resumed` it resets the ref with a
  compare-and-swap, then removes the worktrees of retried nodes that
  `worktree.Adopt` can prove to be the run's own. Anything else stays and is
  reported.
- **`POST /runs/{id}/resume` (F3.3 T9).** The route and the command share the
  preconditions and the composition (`resumecheck.go`); what depends on the
  process is a `resumeHost`. `serve` executes several runs, so it changes neither
  directory nor environment: it resumes only a run of the directory it works in
  (a finishing resume excepted), takes adapters only from its own start flags and
  keeps its policy mode, concurrency, redactions and cancel grace as ceilings.
  `internal/api` only steers: it registers the run in the hub with its recorded
  log before anything is appended and answers `202` once `run_resumed` is durable.
- **`attempt_started` tier fields (F1.6b, schema 22, ADR-0066).** For a loop with
  `loop.tiers`: `tier` (1-based), `adapter`, optional `model`, and
  `escalation_reason` (`tier_exhausted` or `identical_evidence`) on the first
  attempt of each later tier. Readers reject them below 22; a loop without tiers
  has none.
- **`baseline_check` (F1.4c, schema 23, ADR-0067).** The classification (`red`,
  `baseline_green`, `check_broken`), exit code, reason and bounded, redacted Check
  Result of the one check run before attempt 1 of a loop with `loop.baseline`. It
  names the node run and no attempt. Readers reject it below 23. From schema 28 it also holds the
  optional `golden` result of a `golden_patch` proof (classification, exit code, reason and Check
  Result, without the patch or its path); readers reject that below 28.
- **`policy_violation` widened (F3.9a, schema 24, ADR-0086).** The permission value
  `secrets` (a secret found in a workspace, F3.9a T6b) and the reason `scan_unobserved`
  (a scan window that could not be read, #448). Readers reject either below 24.
- **`run_interrupted` (F3.4, schema 25, ADR-0091).** Run-scoped, with the closed
  `reason` `hangup`. A runner that stores accepted values appends it when a SIGHUP
  stops the run, in place of the run-scoped `cancel_requested`. It is evidence, not
  state: the run gets no `run_finished`, so it reads as `interrupted` as after a
  crash, and a resume ignores the event. Afterwards only facts of node runs that
  had started may follow. Readers reject it below 25.
- **`attempt_finished.duration_ms` (F0.6, schema 26, ADR-0093).** The attempt's own
  time, without the wait for its batch. Readers reject it below 26.
- **Moment of recording (F0.4, ADR-0106, no schema change).** The coordinator records a
  result when its node ends, while siblings of the batch still run, so the log keeps it
  after a crash. The order of events between nodes that run together depends on timing;
  the order within a node, and the integration order of isolated units, do not.
- **`usage_recorded` (F3.10a, schema 29, ADR-0107).** What one Agent call reported it used, written when the call
  returns, for every outcome. Numbers and a currency code only; an absent member is unknown. Readers reject it
  below 29.

## Selected values (schema 16)

Event schema 16 (ADR-0040, F2.3b) lets `value_recorded` carry `select`: the
member of a `json` value that a node input received through a schema-v1
binding with a JSON Pointer. The runtime resolves the pointer when the consumer's
inputs resolve; a missing path or a member of another type is the consumer's
`binding` failure before it starts, and nothing is converted. With recording on
(ADR-0023) it records the selected member on the consumer's node run, with no
attempt and the input's name as `port`, before `node_ready`. The source's whole
value keeps its own event. A reader below schema 16 rejects such a log.

## Workspace isolation facts (F3.1)

Event schema 11 adds five typed, bounded facts for isolated Agent and Shell units:
`workspace_prepared`, `workspace_integrated`, `workspace_conflict`,
`workspace_released` and the run-level `source_workspace_changed`. They are
retained outside progress limits, deeply copied and fsynced by the run store.
The coordinator in `internal/runtime` emits `workspace_prepared` before an
isolated node's first attempt, `workspace_integrated` or `workspace_conflict`
after `attempt_finished` of the accepted attempt, and `workspace_released` when
the node run ends (retention `never|failed|always`). Git operations stay in
`internal/worktree` behind a consumer-owned `runtime.WorkspaceManager` port that
the CLI composes.

The source guard (`source_workspace_changed`) is part of the same schema. When at
least one isolated node exists, the runtime captures the source checkout with
`gitstate.Capture` during preflight, before `run_started`, and compares it before
`run_finished`. A difference is emitted as one run-level, unattributed fact with
sorted, bounded paths; a failed or timed-out inspection (the capture hashes
ignored files, see ADR-0016) is emitted with `indeterminate: true` and no paths,
and an unchanged source emits nothing. The guard never changes run status.

With `workspace_view: integrated` (F3.1b, ADR-0077, event schema 27) the coordinator builds one view commit per
node run before its worktree is created: the run base plus the integrated units the node depends on, each merged
against its own base, kept at `refs/tarmind/<run>/views/`. `workspace_prepared` then names the view and its units.
An isolated Agent starts there and integrates against it; a Shell or `command` Gate gets a worktree that is never
integrated. The port is the optional `runtime.WorkspaceViews`.

## Attempt diff facts (F2.8b)

Event schema 12 adds the typed, bounded `attempt_diff` fact (ADR-0026). It is
recorded only when diff recording is enabled: one event per changed file (path,
change kind, hashes, sizes, line counts and a patch of at most 16 KiB, or an
`omitted_reason`) and one summary event per attempt with an empty path. The
payload shape and its validation live in `internal/domain/events/diff.go`; the
patch text comes from the pure `internal/domain/diff` package. Capture
(`internal/adapter/attemptdiff`), redaction and budgets are implemented behind `--record-diffs`. Readers of schemas 1-11 decode
unchanged, and a schema 11 stream containing `attempt_diff` is invalid.

A finished isolated unit has no recorded end while it waits for a unit with a lower
node ID to return (ADR-0106 decision 2). Known limits of F3.1: downstream isolated nodes do not see upstream file changes
(every unit starts from the run's base commit and data flows through ports), standalone Shell,
Gate and Human nodes are not isolated, Agent task text must not ask the
agent to stage or commit (Codex's sandbox cannot write the worktree index),
untracked and ignored source files are absent from worktrees, leftover
worktrees and refs are removed only on request (`runs worktrees`, ADR-0095),
and the feature supports Linux and macOS only.
Readers accept every earlier schema and older streams contain none of these facts. See
ADR-0024.
