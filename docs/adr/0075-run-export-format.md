# ADR-0075 - Run export format: JSON and CSV from the event log

**Status:** accepted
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

Accepted by the owner on 2026-12-20, including its amendments up to that date; the amendment of 2026-12-27 was
accepted on 2026-12-31 (#740 D9 = A).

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
   quoting, UTF-8 without BOM. Reason: these are the facts F3.7-AC2 lists. `usage_currency` as column 13 is
   **proposed; owner to confirm** (F3.7-Q2), because a cost without currency is ambiguous and the JSON already
   has it. Every text value that reaches a cell is either validated (`usage_cost` a non-negative plain
   decimal, `usage_currency` `^[A-Za-z]{3,8}$`, token counts non-negative integers, otherwise unknown) or, for
   the free-text `reason_code`, prefixed with `'` when it starts with a CSV formula trigger.

   *Amendment 2026-12-19 (owner decision F3.7-Q2):* the CSV has **12 columns**, ending with `usage_cost`;
   there is no `usage_currency` column. A cost without its currency is read with the JSON export, which keeps
   the validated `currency` member unchanged. Adding the column later is allowed only as an appended column
   (decision 5, spec requirement 4).
4. **Secrets.** The export is produced from already-redacted events and adds no new text source; a test
   plants a secret through the F3.8 env provider and asserts it is absent from both formats. Reason: this is
   the evidence F3.8-AC1 needs; a second redaction layer would hide bugs in the first.
5. **Stability.** `export_schema_version` is a separate contract from the event schema. Additive JSON
   fields are documented as minor changes without a version bump. A new CSV column may only be appended after
   the last existing column; inserting, reordering, removing or renaming a column, or removing or renaming a
   JSON field, bumps the version. Reason: consumers are external scripts that must not break on event schema bumps.

   *Amendment 2026-12-20 (owner decision #335 D1 = A):* appended `run.reason`, no version bump. The JSON
   document gains a top-level `reason` member after `nodes`: the closed terminal cause recorded in
   `run_finished.reason` (ADR-0028: `interrupt`, `user_cancel`, `run_timeout`, `sibling_failed`,
   `node_timeout`). It is omitted, following the unknown-value rule, when the run recorded no reason (a run
   that succeeded or failed without a cause, a log older than event schema 13, an interrupted run without
   `run_finished`) and when the recorded value is outside that closed vocabulary, so no free text reaches it.
   `export_schema_version` stays `1`, and the CSV keeps its 12 columns (decision 3 amendment).

   *Amendment 2026-12-27 (resumed runs, F3.3 / ADR-0070, #207; accepted by the owner on
   2026-12-31, #740 D9 = A):* a node that a resume retried has several node runs, which this ADR did not foresee.
   For such a run, in JSON and CSV:

   - attempts are listed node run after node run in log order, then by number, so numbers can repeat;
   - an attempt of an abandoned node run (one that a later node run of the same node replaced) without an
     outcome is `cancelled` and does not take the node's `failure_kind` as its reason. An abandoned node run
     that started without attempt events is one synthetic `cancelled` attempt; one that never started and
     recorded no check, decision or usage is not listed;
   - a duration that would span two processes is unknown and omitted;
   - node-level checks, decisions and usage belong to the last attempt of the node run that recorded them,
     not to the node's last attempt (this narrows Consequences for resumed runs only);
   - the export does not say that a run was resumed.

   `export_schema_version` stays `1`: no field, column or status word is added, removed or renamed, and the
   export of a run that was never resumed is unchanged. The changed order, status, duration and attachment
   touch only resumed runs; `runs resume` ships together with this rule, so no earlier export of one exists.

   *Amendment 2027-01-01 (unfinished secret search, F3.8, #723; proposed, awaiting the owner):* a `reason_code` cell
   that was empty beside a `green` verdict can now hold the reason of a secret search that was not done
   (`secret_scan_unobserved`) or was done only in part (`secret_scan_incomplete`), following ADR-0029, "secrets on
   Windows", S5. A `failure_kind` is never replaced. This changes the value of an existing cell, also when an older run
   is exported again. The columns, the JSON export and `export_schema_version` (`1`) are unchanged.
6. **Artifact bundle manifest** (roadmap "opcjonalny") and every export of artifact or other content are
   out of v1 and deferred to the derived feature **F3.7b** (registered `not_started`, depends on F3.5 and
   F3.7). F3.7b also owns the `runs artifact` command and the artifact content export that ADR-0074 (decision D5) defers to F3.7b. The `serve`
   route and the Run Inspector export button are deferred to **F3.7c**. Reason: F3.5 is not implemented, and
   one public surface is frozen at a time.

   *Note 2027-01-01:* by the F3.7b spec (#739), the bundle and the content export are in **F3.7d**; F3.7b keeps `runs artifact`.
7. **Event schema.** No change. The export reads events of every schema version the store can read and
   ignores unknown newer fields. Consequence: usage is exported only under the three conditions in
   Consequences.
8. **Placement.** The code lives in the adapter package `internal/adapter/runexport` (serialization is an
   adapter concern; archtest classifies it by prefix). It imports only `internal/domain/events` and the
   standard library; `cmd/agentplane` maps `store.Read` and `yamlgraph.Parse` results into its input. Reason:
   an `internal/export` package would be unclassified, and a store-family package importing `yamlgraph` would
   break layering rule R2.
9. **Dependencies.** F3.7 depends on F3.2 only; `depends_on: ["F3.5"]` is removed from the registry entry and
   from the proposed dependencies in `docs/roadmap.md`. The roadmap source lists no dependencies for F3.7; the
   F3.5 edge was a planning proposal for the optional bundle manifest, which moves to F3.7b together with the
   dependency. Reason: v1 reads only the event log and `graph.yaml`, and keeping the edge would block a P0
   export on an unrelated store.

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
  and are attached to the node's last attempt (in a resumed run: the last attempt of the node run that
  recorded them, decision 5 amendment 2026-12-27).
- Node type needs `graph.yaml`; a missing or unparsable snapshot yields an empty `node_type`.
- A second public contract (export format) to maintain next to the event schema.

## Compatibility and migration

No change to graphs, events, storage or existing commands; `runs export` is new. Old logs export with fewer
facts (for example no attempts before schema 6, no repo context before schema 15). Future export versions
coexist with v1 by `export_schema_version`; v1 output for a given run changes only by additive fields
(resumed runs: see the decision 5 amendment of 2026-12-27; an empty `reason_code`: see the one of 2027-01-01, proposed).

## Validation

Acceptance criteria 1-14 of `docs/features/F3.7-export.md`: an independent `encoding/json` reader test, a
CSV reader test, goldens pinning the schema version and columns, the CSV formula-injection and usage
validation cases, and the secret and usage evidence tests
(T5) that close the F3.8-AC1 note and record the conditional F3.10-AC2 evidence, plus a read-only test (run
directory unchanged by an export) and archtest without a baseline entry.
