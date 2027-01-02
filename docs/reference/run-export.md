# Run export format v1

This is the schema of the run export (F3.7, [ADR-0075](../adr/0075-run-export-format.md), accepted). One run is
exported as a JSON document or a CSV table. Both are derived from the run's retained events and the node types
of its graph snapshot. They contain metadata only: no log text, no recorded values (except the validated usage
members below, if the run recorded them), no diffs, no approval prompts or comments, no artifact content.

The writers are `runexport.WriteJSON` and `runexport.WriteCSV` in `internal/adapter/runexport`; the
`runs export` command below exposes them.

## Command

```text
tarmind runs export RUN_ID --format json|csv [--output FILE] [--store-dir DIR]
```

`--store-dir` defaults to `.tarmind/runs`, as for `runs list` and `runs show`. The document goes to stdout
unless `--output` is given. `--output` is written to a temporary file in the target directory (mode 0600) and
renamed into place, so a failure never leaves a partial or temporary file; an existing file is replaced only by
that rename. The command reads the run only through the store's read path: it emits no event and leaves the
run directory's file names, bytes and modification times unchanged. Only node ids and types are taken from the
`graph.yaml` snapshot; when the snapshot cannot be parsed every `node_type` is omitted and a warning is printed
on stderr.

| Exit | When |
| --- | --- |
| 0 | exported (also for an `interrupted` run; a log ending in a torn line exports its readable prefix with `truncated: true` and a warning on stderr) |
| 1 | the output could not be written (for example a missing directory), or stdout failed |
| 2 | usage error (no run id first, `--format` missing or not `json`/`csv`, unknown flag); the run is still running or starting; `--output` does not name a file (it ends in a separator, `.` or `..`); `--output` resolves inside `--store-dir` (its directory is resolved as the file system resolves it, symlinks before `..`, and compared by directory identity, not by path text; the file is then written to exactly that resolved path) |
| 4 | invalid run id, missing run, corrupt log or a log from a newer event schema |

On platforms without advisory file locks a live run reads as interrupted, so the running refusal is best effort
there.

## API route

`GET /runs/{id}/export?format=json|csv` on the loopback API of `serve` (F3.7c, ADR-0100) answers the
same bytes as the command for the same stored run, with `Content-Type` `application/json` or
`text/csv; charset=utf-8`, `Content-Disposition: attachment`, `nosniff` and `no-store`. It needs the bearer token,
takes no path and writes nothing. Refusals use the error envelope: 400 `bad_request` (any query but one `format`
of `json` or `csv`), 404 `not_found` (unknown or unreadable run), 422 `unsupported_schema`, 409 `run_running`
(running or starting), 500 `internal`, 503 `unavailable` (a server without an exporter). The command's warnings
on stderr are not repeated. The desktop's "Export…" button in the run inspector uses this route.

## Versioning

`export_schema_version` is `1`. It is independent of the event schema and is the only version a consumer needs
to branch on. Adding a JSON member or appending a CSV column keeps the version. Removing, renaming or
reordering a JSON field, or inserting, removing, renaming or reordering a CSV column, bumps it. Consumers
must ignore JSON members they do not know. Goldens in `internal/adapter/runexport/testdata/export/` pin the
field list and the CSV header.

## Unknown is never zero

A value that was not recorded, or failed validation, is never written as `0` or `""`. In JSON the run fields
`finished_at` and `duration_ms` are always present and `null` when unknown; every other unknown member is
omitted. In CSV an unknown value is an empty cell. A provider-reported `input_tokens` of `0` is written as `0`.

## Determinism

The same run produces byte-identical output: no export timestamp, no map in the output, fixed key order and
row order.

## JSON

UTF-8, two-space indentation, no HTML escaping, one trailing newline. Timestamps are RFC 3339 in UTC with fractional seconds only when non-zero (up to nanoseconds, trailing zeros trimmed).

| Field | Type | Notes |
| --- | --- | --- |
| `export_schema_version` | integer | always first; `1` |
| `run_id`, `graph_id`, `graph_version` | string | |
| `status` | string | `succeeded`, `failed`, `cancelled` or `interrupted` |
| `started_at` | string | omitted when unknown |
| `finished_at` | string or null | always present |
| `duration_ms` | integer or null | from `run_finished`; always present |
| `runtime_version` | string | omitted when not recorded |
| `repo` | object | `name`, `id`, `branch`, `commit`, each omitted when not recorded; the object is omitted when none is |
| `event_schema` | object | `min` and `max` event schema seen in the log |
| `truncated` | boolean | the log ended with a torn line |
| `nodes` | array | nodes with at least one event, ordered by first event |
| `reason` | string | the terminal cause from `run_finished.reason`: `interrupt`, `user_cancel`, `run_timeout`, `sibling_failed` or `node_timeout`; the last member, after `nodes`; omitted when the run recorded none (a run without a cause, a log older than event schema 13, an interrupted run) or the value is outside that list. Added 2026-12-20 without a version bump (ADR-0075 decision 5 amendment, #335) |

`nodes[]`:

| Field | Type | Notes |
| --- | --- | --- |
| `node_id` | string | |
| `node_type` | string | from the graph snapshot; omitted when unknown |
| `status` | string | the last observed state in an interrupted run (`pending`, `ready`, `running`) |
| `failure_kind`, `diagnostic_codes` | string, array | omitted when empty |
| `duration_ms` | integer | omitted when unknown |
| `attempts` | array | never empty; a node without attempt events has one synthetic attempt `1`; see [Resumed runs](#resumed-runs) |

`attempts[]`:

| Field | Type | Notes |
| --- | --- | --- |
| `attempt` | integer | counted per node run, so it can repeat in a resumed run |
| `status` | string | `attempt_finished.outcome`, or the node status for the synthetic attempt |
| `duration_ms` | integer | omitted when unknown, also when the attempt's end was recorded by a later process |
| `checks` | array | always present, possibly empty |
| `human_decision` | string | `approved` or `rejected`; omitted when none |
| `usage` | object | omitted when nothing is known |

An attempt's `duration_ms` is its own time, from its start until its producer and check returned (F0.6,
ADR-0093), including the capture of its changes and, for a last attempt, the closing workspace scan; `0` is a
measured value. The node's `duration_ms` ends when its last worker returned (F0.6). An attempt or node without an
end event, such as a node that a hangup stopped, has no `duration_ms`. A run recorded before event schema 26 has no
such value for its attempts: the export then gives the distance between the `attempt_started` and `attempt_finished`
events, which includes the wait for the other nodes of the batch, so a loop node of such a run can show a shorter
duration than its own attempt.

`checks[]`: `check_id`, `kind`, `verdict` (`green` or `red`), `reason` (omitted when empty), `duration_ms`
(omitted when unknown).

`usage`: `input_tokens`, `output_tokens` (non-negative integers), `provider_cost` (non-negative plain decimal
string), `currency` (3 to 8 ASCII letters), `model_name` (at most 128 bytes). Each member is validated on its
own; a failing member is omitted and the others are kept. A token count above 2^40 (1099511627776) and a cost
above 1e9 or longer than 32 bytes are unknown too.

Usage comes from the attempt's `usage_recorded` event (event schema 29, ADR-0107), which every Agent attempt
whose adapter reports usage has, whatever its outcome; no production adapter reports it yet. A recorded `usage`
output (`--record-values` and a declared output) then adds only `model_name`, so nothing is counted twice. The
event holds a cost that the adapter reported with an exponent (`9.5e-05`) as the same value in plain form
(`0.000095`); in a recorded output such a cost is unknown. An
attempt without the event, as in every older log, has the usage of that output, if the run recorded one.

## Resumed runs

A run can be continued by another process (`runs resume`, F3.3). The export has no field that says so. A node
that was retried has one node run for each try, listed in the order of the log: all attempts of the earlier
node run, then those of the later one, each numbered from 1. An attempt of an abandoned node run that recorded
no outcome is `cancelled`, has no duration and does not take the node's `failure_kind` as its `reason_code`.
An abandoned node run that started without attempt events (a node without a loop) is one such `cancelled`
attempt `1`; one that never started is not listed, unless it recorded a check, decision or usage.
A check, decision or usage stays with the node run that recorded it. No duration contains the time between two
processes: a duration that would is omitted. `started_at` and `finished_at` are wall-clock times and do span it.

## CSV

UTF-8 without BOM, RFC 4180 quoting through `encoding/csv` (a field is quoted only when needed), `\n` line
endings. One header row and one row per attempt, ordered by node first event, node run, then attempt number. Columns, in
this order:

| # | Column | Content |
| --- | --- | --- |
| 1 | `run_id` | |
| 2 | `node_id` | |
| 3 | `node_type` | empty when unknown |
| 4 | `attempt` | |
| 5 | `status` | as the JSON attempt `status` |
| 6 | `verdict` | verdict of the check named by `attempt_finished.check_id`; otherwise `red` if any attached check is red, else `green` if any is attached, else empty |
| 7 | `reason_code` | reason of that check, else the node `failure_kind`, else empty; empty when the check is green and the node succeeded, except beside a secret search that was not finished (see below); cut at 256 bytes on a UTF-8 boundary, including the guard's leading `'` |
| 8 | `duration_ms` | empty when unknown |
| 9 | `human_decision` | `approved`, `rejected` or empty |
| 10 | `usage_input_tokens` | empty when unknown |
| 11 | `usage_output_tokens` | empty when unknown |
| 12 | `usage_cost` | empty when unknown |

A secret search that was not done, or only in part, is `green` because nothing was found. When no check is named by
`attempt_finished.check_id`, the `verdict` is `green` and `reason_code` would be empty, `reason_code` has the reason of
that search: `secret_scan_unobserved` (not done) or `secret_scan_incomplete` (done in part). A `failure_kind` is never
replaced, so the row of a failed step can show `green` without that reason; the JSON export has both, in
`failure_kind` and `checks`.

`model_name`, the currency and the run `reason` have no CSV column. The owner decided on 2026-12-19 (F3.7-Q2, ADR-0075 decision 3
amendment) that v1 has 12 columns without `usage_currency`: read a cost's currency from the JSON export's
`usage.currency`. A currency column may only be added later as an appended column 13.

### Formula guard

A cell starting with `=`, `+`, `-`, `@`, a tab or a carriage return is written with a leading `'` so a
spreadsheet does not read it as a formula. `reason_code` is the only free-text column. Every other column holds
validated values (enums, identifiers, non-negative integers, plain decimals) that
cannot start with those characters in a log the engine wrote; the writer guards them too, because the event log
and the graph snapshot are read as untrusted data (a hand-edited log could carry such a status or node id).

## Limits

Redaction is best effort (F3.8): a secret the redactor did not know about is in the event log and could appear
in the few free-text fields (check `reason`, `reason_code`, `failure_kind`). The run `reason` is not free text:
only a code from the closed cause list is exported. The export adds no new source of text.
