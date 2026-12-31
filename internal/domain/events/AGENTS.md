# Event package guidance

The root `AGENTS.md` applies here. This file adds rules for
`internal/events/` source and tests. Event JSON is a durable contract used by
the CLI, local run store, loopback API and desktop client.

## Find the owner

| Concern | Start here |
| --- | --- |
| Event envelope, type dispatch, schema compatibility and JSON decoding | `event.go` |
| Run-local sequence, retention, optional persistence and live delivery | `emitter.go` |
| Bounded normalized progress and omission payloads | `progress.go` |
| Check Results, typed evidence and legacy schema-4 Gate facts | `gate.go`, `gate_legacy.go` |
| Attempt lifecycle and trace lookup | `attempt.go` |
| Return Envelopes, accepted-unit scope and declared conflicts | `unit.go` |
| Human approval facts and bounded text | `approval.go` |
| Opt-in recorded run values (schema 10; selected values, schema 16, ADR-0040) and their bounds | `value.go` |
| Secret and execution-policy facts, closed vocabularies (schema 14) | `policy.go` |
| Run provenance, `test_command` check kind and `executor_abandoned` (schema 15, ADR-0044; any cancel reason from schema 17, ADR-0061) | `runcontext.go` |
| Workspace isolation facts, closed reason vocabulary, path bounding | `workspace.go` |
| Opt-in attempt diff facts (schema 12), bounds and closed vocabularies | `diff.go` |
| Artifact metadata fact `artifact_recorded` (schema 18, ADR-0074), closed type vocabulary | `artifact.go` |
| `run_started.max_concurrency` (schema 19, ADR-0064) | `concurrency.go` |
| `approval_requested.blast_radius` (schema 20, ADR-0078), closed level and code vocabularies, bounds | `blastradius.go` |
| `run_resumed`, `node_finished.value_ref` (schema 21, ADR-0070) | `resume.go` |
| `attempt_started` tier, adapter, model and escalation reason (schema 22, ADR-0066) | `attempttier.go` |
| `baseline_check`, its closed classifications and the exit-code table (schema 23, ADR-0067) | `baseline.go` |
| `policy_violation` permission `secrets` and reason `scan_unobserved`, their pairings and the schema check (schema 24, ADR-0086) | `policy_secrets.go` |
| `run_interrupted`, its closed reason and the schema check (schema 25, ADR-0091) | `interrupted.go` |
| `attempt_finished.duration_ms` (schema 26, ADR-0093) | `attemptduration.go` |
| view fields of the workspace facts (schema 27, ADR-0077) | `workspaceview.go` |
| `baseline_check.golden`, its closed classifications (schema 28, ADR-0067) | `goldenresult.go` |
| `usage_recorded`, its bounds (schema 29, ADR-0105) | `usage.go` |
| Cancel/timeout facts, closed cause vocabulary, terminal `reason` (schema 13) | `cancel.go` |

## Preserve these contracts

- `Event` is an append-oriented fact identified by `(run_id, sequence)`.
  `Collector` assigns run context, UTC timestamp and a monotonically
  increasing sequence under one lock. Preserve node/attempt correlation and
  the distinction between `node_finished` after a start and
  `node_terminated` before one. The runtime owns state transitions and
  decides when to emit facts; this package owns their shape and collection.
- New events use `SchemaVersion` 29 (`SchemaUsageRecorded`, ADR-0105). JSON readers accept schemas 1 through 29
  with their actual historical payload shapes; in-memory zero is a builder
  convention, not a serialized schema. Keep strict type/payload matching,
  unknown payload-field rejection and the schema-4 legacy Gate payload distinct
  from full Check Results introduced in schema 5. Do not synthesize missing
  historical scope, duration or attempt metadata. `value_recorded` (schema
  10, ADR-0023) carries at most `MaxValueBytes` of already-redacted UTF-8
  text; `value` is omitted only with `truncated: true`, and an untruncated
  value must match its `size_bytes` and `sha256`. The runtime owns redaction,
  the per-run `MaxRunValueBytes` budget and whether recording is enabled.
  From schema 16 (ADR-0040) a `value_recorded` with `select` is the member a
  consumer input received through a selecting binding: it names the consumer
  node run, no attempt, and the input as `port`.
- `policy_evaluated` and `policy_violation` (schema 14, ADR-0029) describe a
  secret by name only and use closed vocabularies; a value, length, hash or
  prefix field needs a reviewed schema change. A permission with `applied: true`
  requires the event-level `applied: true`; the converse is legal.
  `secret_in_workspace` Check Result evidence may carry `secret_name` (additive,
  omitted when empty; only that kind, same grammar as a secret name, never a
  value). `gate.go` repeats the grammar because this package must not import
  `domain/secrets`.
- Lifecycle, evidence, checks, attempt facts, Return Envelopes, approval,
  workspace isolation facts (schema 11, ADR-0024), attempt diffs (schema 12,
  ADR-0026) and cancel/timeout facts (schema 13, ADR-0028) survive progress retention limits. Logs and normalized progress share
  bounded retained and live budgets. An omitted progress event still consumes
  a sequence, so retained traces may have gaps. `progress_omitted` records
  retained and live omissions before `run_finished`; final facts are replay
  only. Live delivery is a bounded FIFO prefix and a slow reader must not
  block `Append`.
- `SetPersist` is an optional synchronous recorder for retained events. It
  runs in sequence order under the collector lock, including terminal facts;
  after its first error, `PersistError` reports the cause and recording stops.
  Keep returned events and snapshots detached from retained payload slices
  and pointers. The store owns durable JSONL history; do not put storage or
  runtime state decisions into this package.
- Keep exposed content bounded at each defined payload boundary; total
  lifecycle and evidence retention has no global fixed limit. Do not add raw
  secrets, private model reasoning, full process environments or unchecked
  error text. Runtime redacts configured values before they reach the
  collector; the collector does not discover or redact secrets. A new payload
  needs explicit validation, cloning, JSON dispatch, schema compatibility
  and tests for malformed and historical data.

Read `docs/features/F0.6-event-model.md` and
`docs/adr/0006-event-model-contract.md` for the base event contract. For
progress, checks, attempts, units and approvals, read the matching active
feature spec and ADR: `F1.3`/ADR-0011, `F1.5`/ADR-0013,
`F1.6`/ADR-0014, `F1.7`/ADR-0015, `F1.8`/ADR-0016 and
`F2.10`/ADR-0017 and `F3.1`/ADR-0024 under `docs/features/` and `docs/adr/`. A change to a
durable event shape or semantics needs its own feature spec and ADR under
the root policy.

## Choose regression tests

- Envelope, type/payload pairs and historical decoding: `event_test.go`,
  `progress_test.go`, `check_result_test.go`.
- Concurrency, sequence, retention, live prefix, persistence and copy
  isolation: `emitter_test.go`, `progress_test.go`.
- Checks, attempts, units, changed-file scope and approvals: `gate_test.go`,
  `attempt_test.go`, `unit_test.go`, `changed_files_test.go`,
  `approval_test.go`, `value_test.go`; workspace facts, bounds and retention:
  `workspace_test.go`; cancel/timeout facts and reason rules: `cancel_test.go`; attempt diffs: `diff_test.go`.
- Producer ordering and redaction: `internal/runtime/events_test.go`,
  `internal/runtime/progress_test.go`; durable replay and API delivery:
  `internal/store/` and `internal/api/` tests.

Run `go test ./internal/events/...` before `make check`. For collector
concurrency changes, also run `go test -race ./internal/events/...`.
Update this guide when an event owner or contract changes.
