# ADR-0075 - Run export format: JSON and CSV from the event log

**Status:** proposed
**Date:** 2026-12-17

## Context

F3.7 needs an export that an independent script can read (F3.7-AC1) and a CSV with duration, attempts,
verdict, human intervention and usage (F3.7-AC2). The registry's "without SQLite" assumes a database; the run
store is an append-only JSONL log (ADR-0027, accepted divergence D11), so the criterion reads "without the run
store's internals or the engine". Raw secrets must never be exported (F3.7 out of scope), and the missing
export blocks the evidence for F3.8-AC1 and F3.10-AC2. F3.5 (artifact store, ADR-0074 in open PR #298) is not
implemented, so the export cannot depend on it.

The event log has no node type (it is in the `graph.yaml` snapshot), no attempt duration (timestamps only) and
no usage event: usage appears only as a recorded `usage` output value (`internal/agent/contract.go:66`,
`internal/domain/events/value.go:41`) when the run used `--record-values`.

## Decision

1. **Command.** `agentplane runs export RUN_ID --format json|csv [--output FILE] [--store-dir DIR]`; stdout
   by default; a `running` run is refused with exit 2 and a clear message. Interrupted and terminal runs
   export. Reason: a running run has no stable summary. No API route and no desktop button in v1: smallest
   contract, and the CLI is the graph-as-contract surface.
2. **JSON.** One document with `export_schema_version: 1`, the run summary (ids, graph name and version,
   status, timings, repo context from the schema 15 `run_started` payload) and nodes, attempts, checks
   metadata derived only from the event log. No raw `log_chunk` text, no recorded values (except the
   whitelisted usage members), no diffs, no artifact content. Reason: export is metadata; content stays local
   and opt-in.
3. **CSV.** One row per attempt (a non-loop node is one row), fixed column order: `run_id, node_id,
   node_type, attempt, status, verdict, reason_code, duration_ms, human_decision, usage_input_tokens,
   usage_output_tokens, usage_cost, usage_currency`. An empty cell means unknown, never 0 (F3.10-AC1). RFC 4180
   quoting, UTF-8 without BOM. Reason: these are the facts F3.7-AC2 lists. **Owner amendment of the planner's
   column list:** `usage_currency` is column 13, because a cost without currency is ambiguous and the JSON
   already has it.
4. **Secrets.** The export is produced from already-redacted events and adds no new text source; a test
   plants a secret through the F3.8 env provider and asserts it is absent from both formats. Reason: this is
   the evidence F3.8-AC1 needs; a second redaction layer would hide bugs in the first.
5. **Stability.** `export_schema_version` is a separate contract from the event schema. Additive fields
   are documented as minor changes without a version bump; removing or renaming a field or column bumps the
   version. Reason: consumers are external scripts that must not break on event schema bumps.
6. **Artifact bundle manifest** (roadmap "opcjonalny") is out of v1 and deferred to a F3.7 follow-up after F3.5
   lands. Reason: F3.5 is not implemented.
7. **Event schema.** No change. The export reads events of every schema version the store can read and
   ignores unknown newer fields. Consequence: usage is exported only under the three conditions in
   Consequences.
8. **Placement.** The code lives in the adapter package `internal/adapter/runexport` (serialization is an
   adapter concern; archtest classifies it by prefix). It imports only `internal/domain/events` and the
   standard library; `cmd/agentplane` maps `store.Read` and `yamlgraph.Parse` results into its input. Reason:
   an `internal/export` package would be unclassified, and a store-family package importing `yamlgraph` would
   break layering rule R2.

## Alternatives considered

### API route first (`serve`) and desktop button

Pros:

- Reaches desktop users without a terminal.

Cons:

- Two public surfaces (HTTP and file format) frozen at once, before the format is proven.
- The sidecar route needs ADR-0019/ADR-0063 style review; the CLI gives the same bytes.

### SQLite-style flat dump (one table of all events)

Pros:

- Trivial to produce; no derivation logic.

Cons:

- Couples consumers to the event schema, which changes (schema 16 today); defeats AC1's independence.
- One row per event is not what AC2 asks for (duration, attempts, verdict per attempt).

### Include log text and recorded values

Pros:

- A fuller offline record.

Cons:

- Largest secret surface (redaction is best effort, F3.8); contradicts "metadata only, content opt-in".
- Unbounded size; logs can be large.

## Consequences

### Positive

- A stable, documented, versioned file for scripts, spreadsheets and audit.
- Unblocks F3.8-AC1 and F3.10-AC2 evidence without any event schema change.
- Pure read: no new state, no new event, no store change.

### Negative / trade-offs

- Usage is exported only when (a) the run used `--record-values`, (b) the Agent node declares a `usage`
  output, and (c) the adapter reports usage; no production adapter does today, and only the accepted
  attempt's outputs are recorded, so failed nodes and red loop attempts have none. F3.10-AC2 is met only
  conditionally until a usage-bearing event is decided with F3.10 (F3.7-Q1).
- One check per attempt is not enough: node-level checks (Gate node, workspace secret-scan) have no attempt id
  and are attached to the node's last attempt.
- Node type needs `graph.yaml`; a missing or unparsable snapshot yields an empty `node_type`.
- A second public contract (export format) to maintain next to the event schema.

## Compatibility and migration

No change to graphs, events, storage or existing commands; `runs export` is new. Old logs export with fewer
facts (for example no attempts before schema 6, no repo context before schema 15). Future export versions
coexist with v1 by `export_schema_version`; v1 output for a given run changes only by additive fields.

## Validation

Acceptance criteria 1-13 of `docs/features/F3.7-export.md`: an independent `encoding/json` reader test, a
CSV reader test, goldens pinning the schema version and columns, and the secret and usage evidence tests
(T5) that close the F3.8-AC1 note and record the conditional F3.10-AC2 evidence, plus a read-only test (run
directory unchanged by an export) and archtest without a baseline entry.
