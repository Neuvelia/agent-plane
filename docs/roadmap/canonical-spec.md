# Canonical specification

**Status:** accepted (owner decisions 2026-11-26)
**Decisions:** ADR-0032 to ADR-0038, ADR-0027 (index: `decisions/README.md`)

This file resolves the contradictions between the two source documents and
the repository:

- **the roadmap:** `docs/reference/full-roadmap-features.md`, a verified copy of
  `agent-control-plane-roadmap-features.pdf`;
- **the architecture plan:** `docs/reference/full-architecture-plan.md`, a
  verified copy of `agent-control-plane-architektura-plan.pdf`.

**Precedence.** This file overrides both source documents wherever it decides
something. The roadmap decides phase scope, priorities and acceptance criteria
(ADR-0036). The architecture plan is background only. Feature specs in
`docs/features/` define the executable contract of one feature and must not
contradict this file. Changing anything here needs an ADR.

## 1. CLI

The binary is **`tarmind`** (ADR-0092, which replaces the name in ADR-0032). The architecture plan's `agentctl`
is superseded.

```text
tarmind graph validate PATH [--json]
tarmind graph permissions PATH [--json]  # requested permissions and what this machine can do about each; read-only, runs nothing (F3.9a T3)
tarmind graph import --from agentctl-v1 SOURCE [--output FILE] [--workdir DIR] [--allow-weaker] [--json]  # one-way translation into a graph file; runs nothing (F0.1a, ADR-0069)
tarmind run PATH [--input key=value]... [--approve NODE]... [--reject NODE]... [--store-dir DIR] [--keep-shell-logs] [--keep-check-output] [--policy-mode audit|enforce] [--run-timeout D] [--cancel-grace D] [--watch | --json] ...  # --run-timeout only shortens the graph's limit, --cancel-grace is the time before a forced kill (F3.4, ADR-0028); --keep-shell-logs needs --store-dir (F3.5, ADR-0074); --keep-check-output also does (F3.5a, ADR-0099); --policy-mode is the runner's mode, a graph can raise it, never lower it (F3.9a T4)
tarmind serve [--store-dir DIR] [--keep-shell-logs] [--keep-check-output] [--policy-mode audit|enforce] [--cancel-grace D] [--<id>-bin ABSOLUTE_PATH]... [--opencode-model PROVIDER/MODEL] ...  # loopback API for the desktop; --<id>-bin registers an Agent adapter (ADR-0060); --policy-mode applies to every run the sidecar starts, no per-run field (F3.9a T4, N3 of #376)
tarmind adapters [--json]                # the adapter table as names only (ADR-0062)
tarmind runs list|show|prune ...
tarmind runs resume RUN_ID [--store-dir DIR] [--approve NODE]... [--reject NODE]... [--retry NODE]... ...  # continues an interrupted --resumable run under the same ID; Linux and macOS (F3.3, ADR-0070)
tarmind runs orphans [RUN_ID] [--terminate] ...  # reports, or with --terminate stops, processes a run left behind (ADR-0083)
tarmind runs export RUN_ID --format json|csv [--output FILE] [--store-dir DIR]  # metadata only, export_schema_version 1 (F3.7, ADR-0075)
tarmind runs artifact RUN_ID ARTIFACT_ID --output FILE [--store-dir DIR]  # the verified bytes of one stored artifact, never to stdout (F3.7b, ADR-0074)
tarmind diagnostics [--output FILE] [--store-dir DIR] [--json]  # allowlisted health report as one JSON file, diagnostics_version 1; read-only, local only (F3.11, ADR-0076)
tarmind self-check                       # runs the embedded check graph, writes nothing (F2.11)
tarmind version
```

`tarmind help [COMMAND]` prints the flags of each command. Exit codes:

| Code | Meaning |
| --- | --- |
| 0 | success |
| 1 | internal error or output write error (a run stopped by a signal still exits 130 when only its output fails); also a `runs orphans --terminate` that refuses or leaves a confirmed group alive |
| 2 | usage error |
| 3 | invalid graph |
| 4 | run failure; also an unknown run ID, every `runs resume` refusal and an artifact `runs artifact` cannot read |
| 124 | the run deadline passed (`--run-timeout` or the graph's limit) |
| 130 | cancelled by Ctrl+C, SIGTERM or SIGHUP, or a resumable run interrupted by a SIGHUP (ADR-0091) |

## 2. State model (ADR-0032)

### 2.1 Domain states (written by the runtime, `internal/domain/run/state.go`)

| Level | States | Terminal |
| --- | --- | --- |
| Node | `pending`, `ready`, `running`, `succeeded`, `failed`, `skipped`, `cancelled` | `succeeded`, `failed`, `skipped`, `cancelled` |
| Run | `running`, `succeeded`, `failed`, `cancelled` | all except `running` |

- The spelling is `cancelled`.
- An exhausted correction loop leaves the node `failed`, with failure kind
  `needs_intervention`.
- A baseline that stops a loop before attempt 1 leaves the node `failed`, with
  failure kind `baseline_green` or `check_broken`; a golden proof that fails
  after a red baseline leaves it `golden_broken` or `check_unproven` (ADR-0067).
- A `test_command` check that exits 126 or 127 after an attempt also leaves the
  node `failed`, with failure kind `check_broken`, without further attempts (ADR-0042,
  amendment 2026-12-30).
- `queued` does not exist until a feature adds queued runs through an ADR.

### 2.2 Derived statuses (computed by readers, never written as events)

| Status | Derived from |
| --- | --- |
| `retrying` | a node with a finished red attempt and a newer attempt started |
| `waiting_human` | `approval_requested` without `approval_decided` |
| `interrupted` (run or node) | no terminal event and no live run lock (F3.2, ADR-0027) |

### 2.3 Mapping of source-document terms

| Source term | Canonical |
| --- | --- |
| roadmap F1.6 `failed_needs_intervention` | node `failed` + failure kind `needs_intervention` |
| roadmap F2.5 `waiting` | `pending` |
| roadmap F2.5 `green` / `red` | `succeeded` / `failed` (a red attempt is an `attempt_finished` fact) |
| roadmap F2.5 `human_waiting` | derived `waiting_human` |
| architecture `PENDING`, `READY`, `RUNNING`, `FAILED` | lowercase domain states |
| architecture `CANCELED` | `cancelled` |
| architecture `CHECKING` | phase: `gate_check` events inside an attempt |
| architecture `CORRECTING` | phase: a new `attempt_started` after a red check |
| architecture `WAITING_FOR_HUMAN` (node/run) | derived `waiting_human` |
| architecture run `QUEUED` | not used (see 2.1) |
| architecture run `INTERRUPTED` | derived `interrupted` (2.2) |

## 3. Event catalog (ADR-0032, snake_case)

Every event carries:

- `event_schema_version` (currently **26**, ADR-0093), `type`, timestamp and `sequence`
  (monotonic per run);
- `run_id`, `node_run_id` and `attempt_id` where relevant;
- `graph_version`;
- a typed payload.

Readers accept every earlier schema and reject newer ones. The code
(`internal/domain/events`) is the source of truth; this table must follow it.

| Type | First schema | Feature / ADR | Architecture-plan name |
| --- | --- | --- | --- |
| `run_started` | 1 | F0.6 / ADR-0006 | `RunStarted` |
| `node_ready` | 1 | F0.6 | `NodeReady` |
| `node_started` | 1 | F0.6 | `NodeStarted` |
| `log_chunk` | 1 | F0.6 | (`AgentOutputChunk` for Shell output) |
| `node_finished` | 1 | F0.6 | `NodeSucceeded` and failures |
| `node_terminated` | 1 | F0.6 | none |
| `run_finished` | 1 | F0.6 | `RunSucceeded` and failures |
| `node_evidence` | 2 | F1.2 / ADR-0010 | `ArtifactCreated` (partly) |
| `text_delta`, `tool_call_started`, `tool_call_finished`, `command_started`, `command_finished`, `file_changed`, `status`, `progress_omitted` | 3 | F1.3 / ADR-0011 | `AgentOutputChunk` |
| `gate_check` | 4 (full check result 5) | F1.4, F1.5 / ADR-0012, ADR-0013 | `CheckStarted` + `CheckFailed` (verdict `red`) |
| `attempt_started`, `attempt_input`, `attempt_finished` | 6 | F1.6 / ADR-0014 | `CorrectionRequested` (a new attempt after red) |
| `return_envelope`, `declared_scope_conflicts` | 7 (changed-files envelope 8) | F1.7, F1.8 / ADR-0015, ADR-0016 | none |
| `approval_requested`, `approval_decided` | 9 | F2.10 / ADR-0017 | `HumanApprovalRequested`, `HumanApproved` |
| `value_recorded` | 10 | F2.3-E6 / ADR-0023 | none |
| `workspace_prepared`, `workspace_integrated`, `workspace_conflict`, `workspace_released`, `source_workspace_changed` | 11 | F3.1 / ADR-0024 | none |
| `attempt_diff` | 12 | F2.8b / ADR-0026 | none |
| `cancel_requested`, `process_terminated` | 13 | F3.4 / ADR-0028 | none |
| `policy_evaluated`, `policy_violation` | 14 | F3.8, F3.9 / ADR-0029 (`policy_evaluated` emitted since F3.9a T4, once per node run before its first attempt, for graphs with a policy or secrets; `scope_root` may be a Windows drive path, ADR-0085; `policy_violation` emitted since F3.9a T6a, with the permission value `secrets` for a secret found in a workspace since T6b, ADR-0029 amendment, read from schema 24 only, ADR-0086) | none |
| `executor_abandoned` | 15 | F3.4 / ADR-0044 | none |
| `artifact_recorded` | 18 | F3.5 / ADR-0074 | `ArtifactCreated` |
| `baseline_check` | 23 (`golden`: 28) | F1.4c / ADR-0067 | none |
| `run_interrupted` | 25 | F3.4 / ADR-0091 | none |
| `usage_recorded` | 29 | F3.10a / ADR-0107 | none |

Schema 15 also adds two things to existing types (ADR-0044):

- the optional `run_started` fields `repo_name`, `repo_id`, `repo_branch`,
  `repo_commit` and `runtime_version` (F2.9, F3.6);
- the `gate_check` kind `test_command` (F1.4b, ADR-0042).

A reader rejects each of them below schema 15.

Schema 16 (ADR-0040, F2.3b) adds `select` to `value_recorded`: the JSON
Pointer whose member a node input received through a selecting binding. Such an
event names the consumer node run, no attempt, and the consumer's input as
`port`. A reader rejects it below schema 16.

Schema 17 widens `executor_abandoned.reason` to every cancel reason
(ADR-0061); readers reject the new reasons (`interrupt`, `user_cancel`,
`sibling_failed`) below 17.

Schema 18 (ADR-0074, F3.5) adds `artifact_recorded`: metadata of one stored
run artifact (artifact id `sha256-<hex>`, `type`, `media_type`, `size_bytes`,
`sha256`, `stream`, `truncated`, `omitted_bytes`, `redactions_applied` and an
optional `failure` code `write_failed`), never content. The producer is the
event envelope (`node_id`, `node_run_id`, and `attempt_id` for a loop attempt, as on
`log_chunk`; ADR-0074 amendment of 2026-12-20, no schema bump). It is validated from schema 18 and emitted by the Shell producer
behind `--keep-shell-logs` on `run` and `serve` (F3.5 T3). A second producer behind
`--keep-check-output` announces the complete output of `test_command` checks as type
`test_output`, served as plain text (F3.5a, ADR-0099).
A reader rejects it below schema 18, and a build older than 18 reports a newer
run as unsupported. It is the canonical counterpart of the architecture plan's
`ArtifactCreated`.

The loopback API reads artifacts (F3.5 T4, ADR-0074 decision 8):
`GET /runs/{id}/artifacts/{artifact_id}`, behind the bearer token and Host check,
takes an id matching `^sha256-[0-9a-f]{64}$` that an `artifact_recorded` event of
that run names; the client never sends a path. The server checks both path levels
with Lstat, compares the opened file with `os.SameFile` and hashes the whole file
before any header. It answers `text/plain; charset=utf-8` for a `log` or
`test_output` (F3.5a, ADR-0099) and
`application/octet-stream` otherwise, with `Content-Disposition: attachment`,
`X-Content-Type-Options: nosniff` and `Cache-Control: no-store`, and serves one
byte `Range` (206) from the verified handle; a multi-range request gets the whole
body. An unknown, malformed or symlinked artifact is 404 `not_found`; a missing
file is 404 with `state: missing`; a size or hash mismatch is 409 `corrupt` with
`state: corrupt` and no file bytes, also for a range that ends before the change.
`GET /runs/{id}` adds `artifacts[]`: each record's metadata, producer
(`node_id`, `node_run_id`, `attempt_id`), `sequence` and `state`
(`available`, `missing` or `corrupt`, from presence and size; a size-0 record is
`missing`), never a path. `runs show` lists the same entries (text and `--json`)
with the file `location` `<store>/<run_id>/artifacts/<hex>`; a text line starts
with the artifact ID. `runs artifact` writes the verified bytes of one of them
to a file (F3.7b).

Schema 19 (ADR-0064 decision 4, F2.5e, #209 slice B) adds the optional
`run_started.max_concurrency`: the per-run bound on concurrently running nodes
the run used, written by both `run` and `serve`. It is the `--max-concurrency`
flag, or for a served run the lower value the loopback API's `POST /runs` asked
for. `POST /runs` takes an optional integer `max_concurrency`: absent or `null`
is the `serve --max-concurrency` default; a non-integer or a value below 1 is
400 `bad_request`; a value above the flag is 422 `max_concurrency_above_limit`
("max_concurrency must be at most N (serve --max-concurrency)"). It is checked
after `graph_path`/`graph_grant` and before the grant lookup, so a refusal
creates no run. A reader rejects the field below schema 19 and a value below 1;
a log written before 19 decodes without it ("not recorded").

Schema 20 (ADR-0078 decision 3, F3.9d T3) adds the optional
`approval_requested.blast_radius`: `{level: "L1"|"L2"|"L3", reasons: [{code,
node_id, path?}], omitted_reasons?}`. The engine computes it when the Human node
builds the request, over every transitive upstream node not already behind an
earlier Human node, from recorded facts only (node type, declared scope,
isolation, Shell `secret_env` and Agent `environment_refs` names, observed
`changed_files` and the `changed_files_scope` check); a missing fact is at least
L2. `code` is from a closed list of eleven, at most 8 reasons are kept and the
rest counted in `omitted_reasons`; `path` appears only on `scope_violation`,
workspace-relative, redacted and at most 1024 bytes. `run.ApprovalRequest` and
`GET /approvals` (`api.PendingApproval`) carry the same object, so a decision
provider and the Inbox receive it. The level is advisory: it never approves,
skips a Human node or changes a Check Result. A reader rejects the field below
schema 20 and an unknown level or code; a log written before 20 decodes without
it ("not computed").

Schema 21 (ADR-0070, F3.3 T2) adds two facts for resuming an interrupted run.
`run_resumed` is a run-scoped event (no node correlation) that a new process
appends first: `{runtime_version, kept, pending, uncertain, retried, waiting}`,
the last five lists of distinct node IDs, each present and possibly empty
(`kept`, `pending`, `uncertain` and `waiting` are disjoint; `retried` is a
subset of `uncertain`: the uncertain nodes that run again with `--retry`; it may
be smaller only when the resume finishes the run without starting a node);
sequence numbers continue the same log. The new node run of a retried node links
to the old one through that node's last `node_started` before `run_resumed`. `node_finished.value_ref` is an optional
map from each accepted output port to the lowercase hex SHA-256 of its private
value file; it appears only on a succeeded node of a resumable run and never
holds a value. A reader rejects both below schema 21 and any unknown field; a
log written before 21 decodes without them. `run --resumable` writes `value_ref` and a resume writes `run_resumed`. The
terminal `reason` vocabulary is unchanged: `runs resume` with an uncertain node
and no `--retry` for it is refused with `E_RESUME_UNCERTAIN_NODES` before any
append, and the run stays `interrupted` (ADR-0070, amendment 2026-12-22, owner
decision F3.3-Q8 = a). A resume that only finishes the run (a pending run
cancel, a failed node, a used-up run limit, a graph output that reads a
succeeded node without a `value_ref` entry) starts no node, needs no `--retry`,
checks no value, workspace or integration ref and never moves the ref (ADR-0070,
amendment 2026-12-23, F3.3-Q9 and Q11 = a). Such a resume finishes the run
`failed` for a failed node, else `cancelled` for a recorded run cancel, else
`cancelled`/`run_timeout` for a used-up run limit, else `failed`/`graph_output`
when a graph output reads a succeeded node without a `value_ref` entry, also while
other nodes are unfinished (F3.3-Q12, F3.3-Q13).

Schema 22 (ADR-0066 decision 7, F1.6b) adds four optional fields to
`attempt_started` of a loop that declares `loop.tiers`: `tier` (1-based),
`adapter`, `model` (absent while the tier names none; no adapter of the first
slice does) and, on the first attempt of each later tier, `escalation_reason`
(`tier_exhausted` or `identical_evidence`). A loop without tiers emits none of
them. A reader rejects them below schema 22, an unknown reason, and any of the
last three without `tier`.

Schema 23 (ADR-0067 decision 6, F1.4c) adds `baseline_check`: the one run of a
`test_command` loop check before attempt 1, for a loop that declares
`loop.baseline`. It names the node run and no attempt. Payload: `classification`
(`red`, `baseline_green` or `check_broken`), `exit_code` and `check` (the
version-1 Check Result), both absent only when the check could not start, and
`reason`, present exactly when the classification stops the node. `baseline_green`
and `check_broken` are also failure kinds of that node and its run. A reader
rejects the type below schema 23, an unknown classification and an exit code that
contradicts it. A baseline that gave no classification (check timeout, signal,
unusable result) emits no `baseline_check`; the node fails as `executor` with
`E_BASELINE_CHECK_TIMEOUT`, `E_BASELINE_CHECK_SIGNAL` or `E_BASELINE_CHECK_ERROR` in
`node_finished.diagnostic_codes`.

Schema 28 (ADR-0067 decision 6, F1.4c) adds the optional `golden` object to
`baseline_check`, for a `red` baseline of a loop with `golden_patch`:
`classification` (`green`, `check_unproven` or `golden_broken`), `exit_code`,
`check` (the version-1 Check Result) and `reason`. `green` has a check and no
reason; `golden_broken` has a reason and no check; `check_unproven` has a reason,
and no check only when it could not start. A proof without an answer records no
`golden`. A reader rejects `golden` below schema 28.

Schema 24 (ADR-0086, F3.9a, #448 decisions 1 and 2 = A) widens `policy_violation`:
the permission value `secrets` (added by F3.9a T6b inside schema 14 and moved here)
pairs with `secret_in_workspace` or the new reason `scan_unobserved`, and
`scan_unobserved` pairs with `secrets` or `paths_write`. `scan_unobserved` names a
node run whose scan window, opened for a secret grant or a detected `paths.write`,
could not be read: enforce mode blocks the node (`outcome: blocked`, a red
`execution_policy` Check Result, failure kind `policy_blocked`), audit mode records
it (`outcome: recorded`); its evidence is empty. A window closed unread after its node
ended gives the same violation after `node_finished`, with no red `execution_policy`
Check Result and an unchanged failure kind (#455 decision 2 = A). Enforce preflight refuses
a node that holds a secret where the window could not open: `policy_unenforceable`, no
events (#455 decision 1 = A). A reader rejects both
values below schema 24.

Schema 25 (ADR-0091, F3.4, #533) adds `run_interrupted {reason: hangup}`: the live
runner was hung up (SIGHUP) in a run that stores accepted values and stops it without
ending it. It is run-scoped, names no node, stands in place of the run-scoped
`cancel_requested` and never follows `run_finished`. The run status stays derived
(`interrupted`), and a resume ignores the event. A reader rejects it below schema 25
and with any other reason.

From schema 26 `attempt_finished` may carry `duration_ms`, the attempt's own time (ADR-0093).

Schema 29 (ADR-0107, F3.10a; accepted by the owner on 2027-01-01, #737 D1 = A) adds `usage_recorded`: the token
counts, cost and currency one Agent call reported, all optional, numbers and a currency code only. It names the
node run and, in a loop, the attempt, and is written for every outcome, with no flag. An absent member is unknown,
never 0. A reader rejects it below schema 29, and a build that knows only schema 28 cannot open such a log.

## 4. Graph format (ADR-0033)

`docs/graph-spec.md` is the full contract. The essentials:

- **Fields:** `schema_version` (0, or 1 when a binding uses `select`; ADR-0040), `id`, `name`, `metadata`, `inputs`, `nodes`,
  `edges`, `graph_input_bindings`, `outputs`, plus optional `units`, `secrets`,
  `limits`, `policy` (F3.9, ADR-0029; `human_gate_at` F3.9d, ADR-0078) and `layout`. Unknown fields are errors.
- **Edges** bind a concrete source output to a concrete target input
  (`from: a.outputs.x`, `to: b.inputs.y`). No ordering-only edges, no
  `depends_on`, no `foreach`, no `when`. `{{ }}` is never interpolated. In
  schema v1 an edge or graph input binding from a `json` source may carry
  `select`, an RFC 6901 JSON Pointer; only the selected member crosses it, with
  no conversion (F2.3b, ADR-0040).
- **Graph version** is the computed semantic hash `graph_version`. Layout
  metadata does not change it. There is no field for an author-written version.
- **JSON** files are accepted through the YAML parser. A contract test
  (`TestJSONAndYAMLGraphsAreEquivalent`, #179) proves equal definitions and
  equal semantic versions.
- **Node types:** `shell`, `agent`, `gate`, `human`. An unknown type is a
  validation error (#178).

Example. `tarmind graph validate` passes it with no diagnostics, and a run
with `--input topic=x` outputs `left:x+right`:

```yaml
schema_version: 0
id: canonical-example
name: Canonical example

metadata:
  description: Two independent branches joined by an explicit data binding.

inputs:
  topic:
    type: string
    required: true

nodes:
  left:
    type: shell
    inputs:
      topic: {type: string, required: true}
    config:
      command: /bin/sh
      args: ["-c", 'printf "left:%s" "$TOPIC"']
      input_env: {topic: TOPIC}
    outputs:
      stdout: {type: string, required: true}

  right:
    type: shell
    config:
      command: /usr/bin/printf
      args: ["right"]
    outputs:
      stdout: {type: string, required: true}

  join:
    type: shell
    inputs:
      left_text: {type: string, required: true}
      right_text: {type: string, required: true}
    config:
      command: /bin/sh
      args: ["-c", 'printf "%s+%s" "$LEFT" "$RIGHT"']
      input_env: {left_text: LEFT, right_text: RIGHT}
    outputs:
      stdout: {type: string, required: true}

edges:
  - {from: left.outputs.stdout, to: join.inputs.left_text}
  - {from: right.outputs.stdout, to: join.inputs.right_text}

graph_input_bindings:
  - {from: inputs.topic, to: left.inputs.topic}

outputs:
  result:
    from: join.outputs.stdout
```

The architecture plan §11 example (`version: 1`, `depends_on`, `foreach`,
templating) is an outdated sketch. Dynamic fan-out is the future entry `FX.1`.

## 5. Agent adapter interface (ADR-0034, ADR-0009)

```go
type AgentAdapter interface {
    ID() AdapterID
    Detect(context.Context) (CapabilityReport, error) // tri-state capabilities
    Execute(context.Context, AgentExecutionInput) (AgentExecutionOutput, error)
}
// Optional: ExecuteWithNormalizedProgress for streaming (F1.3).
```

| Roadmap / architecture operation | Canonical form |
| --- | --- |
| detect capabilities | `Detect` |
| execute | `Execute` |
| stream events | the optional progress interface |
| cancel | `ctx` cancellation |
| collect outputs | the `Execute` result: summary, changed files, artifacts, raw metadata, usage |
| prepare | not present; adding it needs an ADR |

Capabilities v1 (ADR-0109): `GET /capabilities` carries `streaming`, `structured_output` and `usage_reporting` on
an `available` agent adapter row. Each is yes, no or unknown (absent). Yes needs a recorded run of the real CLI, no
needs the adapter's own code; anything else is unknown.

Unknown usage is `nil`, never `0`.

## 6. Units, retry and blast radius (ADR-0036, ADR-0037)

- **Units** are static loop nodes (`unit_id = node_id`, ADR-0015). Retry
  touches only the red unit. Dynamic fan-out is the future entry `FX.1`.
- **Test commands as checks** run only as the embedded Gate of a loop
  (`kind: test_command`, F1.4b, ADR-0042). A standalone Gate stays read-only
  (ADR-0012).
- **Blast radius:** the consequence model (L1–L3) belongs to the derived entry
  F3.9d under F3.9 (ADR-0071, ADR-0078). The engine computes the level and
  records it on `approval_requested` (event schema 20); the F2.10 panel shows it
  beside the checks, changed files and the recorded attempt diff.

## 7. Storage, stack and layout (ADR-0027, ADR-0035)

- **Run history:** a JSONL event log per run, a rebuildable `summary.json` and
  `store.json` retention. No SQLite.
- **Stack:** Go runtime and CLI; Electron + React desktop. No Tauri.
- **Layout:** `cmd/` + `internal/`. The roadmap §10 package names are
  ownership areas (`owner_package` in `features.yaml`):

| `owner_package` | Directories |
| --- | --- |
| `graph-schema` | `internal/domain/graph`, `internal/adapter/yamlgraph`, `internal/fields` |
| `execution-core` | `internal/runtime`, `internal/app`, `internal/domain/run` |
| `event-model` | `internal/domain/events` |
| `adapters` | `internal/shell`, `internal/agent`, `internal/gate`, `internal/capability` |
| `workspace-manager` | `internal/worktree`, `internal/gitstate`, `internal/proctree`, `internal/adapter/envsecrets`, `internal/adapter/secretscan`, `internal/domain/secrets` |
| `local-store` | `internal/store` |
| `runner-daemon` | `internal/api`, `cmd/tarmind` (`serve`) |
| `cli` | `cmd/tarmind` |
| `ui` | `desktop/` |
| `cloud-api` | none yet (Phase 4+) |
| `release` | `scripts/`, `.github/`, packaging (REL entries) |

## 8. Invariants

These come from roadmap §2 and AGENTS.md and are checked at every re-audit:

1. **Local-first:** no mandatory remote service; listeners bind to loopback only.
2. **The graph is the contract:** a graph file runs without the UI, and the UI
   edits the file.
3. **Node ≠ agent:** no LLM for deterministic transformations.
4. **Retry the smallest unit:** accepted siblings are never rerun.
5. **Evidence before confidence:** a gate uses tests, exit codes or scope, not
   model judgment.
6. **Human gate by blast radius:** the model belongs to F3.9d (ADR-0071).
7. **Trace is the product:** every state transition emits an event, and every
   red verdict has a reason and evidence.
8. **The cloud runs no arbitrary command:** no endpoint executes arbitrary
   commands outside a graph run.
9. **No secrets** in graphs, events, logs or exports.
10. **Unknown is not zero** in any metric.
