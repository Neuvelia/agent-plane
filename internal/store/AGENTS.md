# Run store guidance

The root `AGENTS.md` applies here. This file adds rules for
`internal/store/` source and tests. The store owns local run-history files;
it does not execute graphs or define event payloads.

## Find the owner

| Concern | Start here |
| --- | --- |
| JSONL writer, directory layout, permissions and fsync | `store.go`: `Writer`, `Append`, `open`, `Close` |
| Readback, summaries, corruption and run-ID validation | `read.go`: `Read`; `read_log.go`: `readableLog`; `store.go`: `ValidRunID` |
| Listing and the rebuildable per-run `summary.json` snapshot (F3.2) | `list.go`: `List`; `snapshot.go` |
| `accepted_tiers` of the snapshot, derived from the log and kept out of the API (F1.6b) | `acceptedtier.go` |
| Reopening an interrupted run for appending (F3.3 T4a, ADR-0070) | `reopen.go`: `Store.Reopen`, `Reopening.Proceed`, the reopened `Writer`; `reopen_deferred.go`: `DeferredWriter`, which proceeds on the first event |
| Read-only health listing for `diagnostics` (F3.11): writes nothing, follows no link inside the store, keeps no events | `inspect.go`, `inspect_log.go` |
| Retention in `store.json` and the prune plan/execute pair (F3.2) | `format.go`: `Retention`; `prune.go`: `PlanPrune`, `Prune` |
| Local artifact files: writer, caps, content address, read states (F3.5 T1, ADR-0074 proposed) | `artifact.go`: `Artifacts`, `ArtifactStream`; `artifact_read.go`: `OpenArtifact`; `artifact_content.go`: `ReadArtifact` (verified bytes in memory, F3.7b) |
| Artifact listing of a run from its events, lookup by id, CLI file location (F3.5 T4) | `artifact_list.go`: `RunArtifacts`, `RecordedArtifact`, `ArtifactLocation` |
| Owned-process record `processes.jsonl` (F3.4 O2, ADR-0083): line format, writer, recorder for one node, end of a run, reader | `process_format.go`; `process_record.go`: `Writer.RecordProcesses`, `ProcessRecord`; `process_recorder.go`; `process_close.go`; `process_read.go`: `ReadProcesses` |
| Continuing the record of a resumed run (F3.4 O6, ADR-0083 decision 7) | `process_reopen.go`; `reopen.go`: `Reopening.Processes` |
| Read-only run IDs, lock probe and status for the process reports (ADR-0083) | `process_scan.go` |
| The record held under the run lock for `runs orphans --terminate`: `LockProcessRecord`, `Segments`, `Resolve` (ADR-0083 decision 5) | `process_resolve.go` |
| Resumable runs (F3.3 T1, ADR-0070): value files `values/<sha256>.json`, launch manifest `resume.json`, their readers | `value_file.go`: `KeepValue`, `ReadValue`; `manifest.go`: `NewResumableWriter`, `ReadManifest` |
| Store preflight and CLI `run`/`runs list/show` behavior | `cmd/tarmind/cli.go`, `cmd/tarmind/runs.go` |
| Served-run persistence and client-visible failure handling | `cmd/tarmind/serve.go`, `internal/api/server.go` |
| Event schema, retention and sequence assignment | `internal/events/AGENTS.md`, `internal/events/emitter.go` |

## Preserve these contracts

- A run has `<store>/<run_id>/events.jsonl` and a `graph.yaml` byte copy of
  the executed definition. `NewWriter` is inert until the first `Append`;
  the first event supplies the run ID. Accept only lowercase UUID-shaped run
  IDs for directory names and reads. Use an exclusive run directory and log
  creation so a second writer cannot overwrite a run. Newly created
  directories use 0700 and files 0600; `MkdirAll` does not tighten an
  existing store directory. `createDir` (`gitignore.go`) writes a `*`
  `.gitignore` only into a directory it created, and never overwrites one
  (ADR-0027 amendment; `gitignore_test.go`). Do not widen permissions or trust request paths.
- Write one already-redacted, retained event per JSON line without changing
  its payload or sequence. The collector decides retention and assigns
  sequence; gaps from omitted progress are valid. A non-progress event is
  synced before `Append` returns. Progress/log chunks are written and synced
  by the next non-progress event or `Close`. This protects acknowledged
  lifecycle facts against process kill, not power loss: directory entries
  and `graph.yaml` are not fsynced. A blocked filesystem can block the run.
- `Read` must validate the event schema, run ID, increasing sequence, first
  `run_started` and absence of facts after `run_finished`. A log without a
  terminal fact is `interrupted`; an invalid or incomplete final line may be
  marked `truncated` while earlier events remain readable. Mid-log
  corruption is an error. `List` scans directories newest first, skips
  foreign entries, and reports unreadable run directories as `corrupt` with
  a reason instead of silently dropping them. `Read` answers `ErrNoRun` only when
  the run directory is absent; a directory that lacks a file is a damaged run. A finished run is listed from
  its `summary.json` without parsing the log, but only while the snapshot names
  the run, describes a complete finished log and its `log_bytes` equals the
  log size; otherwise the log decides and the snapshot is rewritten best effort
  (never while the run lock is held, never as a listing error). The log is the
  only authority. There is no store-wide index.
- `Read` fixes the end of the complete lines before it reads them
  (`readableLog`): those never change, while a resume replaces a torn final line.
  Never read the log on past that end.
- `Reopen` takes the run lock (bounded retries, never waiting for a live
  writer), reads and validates the whole log and writes nothing to it; it may
  create only a missing `run.lock` in an existing run. It does not use `Read`,
  which would report the run it locks as live. Refusals are typed:
  `ErrRunNotFound`, `ErrRunLocked`, `ErrRunTerminal`, `ErrCorruptLog`,
  `*UnsupportedSchemaError`, `*FormatError`; the store knows no CLI codes.
  `Close` leaves the log byte-identical. `Proceed` alone removes the torn tail
  (every byte after the last newline, through a non-append handle because of
  Windows), syncs and returns a `Writer` that accepts `run_resumed` first (and
  only once), then only this run's events with rising sequences (gaps stay
  valid) up to `run_finished`; `Proceed` refuses a log that changed; a refused
  event writes nothing and latches. `Summary.ResumeCount` counts `run_resumed`;
  `RuntimeVersion` stays the version that started the run. For a run with a
  manifest the reopened writer also keeps values (`KeepValue`), so a resumed run
  can be resumed again; the manifest and input values are not rewritten.
  A reopened writer continues the owned-process record when `RecordProcesses` is
  called (also on the `DeferredWriter`) before `run_resumed`; `processes.jsonl`
  is not touched before that event is about to be appended. `Proceed` looks for
  the manifest before it truncates and fails when the answer is not yes or no.
  A caller that may still refuse after choosing its writer uses
  `DeferredWriter`: nothing changes before the first event, `KeepValue` is an
  error until then, and `Close` without an event leaves the log as it was.
- CLI `run` stores history only with `--store-dir`; `runs list/show` and
  `serve` default to `.tarmind/runs`, and the server stores every run.
  `Check` probes writability before execution. The writer latches the first
  write/sync failure and stops further writes; `Close` flushes and closes an
  opened log. The caller owns error policy: CLI `run` still presents the
  execution result and exits with a persistence error; `serve` cancels a run
  and stops forwarding events when storage fails. Do not move scheduler or
  client policy into `store`.
- The store copies graph bytes and adds no redaction. CLI `run` refuses to
  store a graph containing a configured `--redact-env` secret, including a
  parsed string value hidden by YAML escapes or folding; `serve` applies the
  same refusal to its own `--redact-env` secrets. Keep this check before any
  run starts. Event redaction happens before `Writer.Append`; neither the
  store nor its file permissions make arbitrary graph bytes safe to persist.
- Opt-in `value_recorded` facts (ADR-0023) are ordinary non-progress events:
  they are written and synced like lifecycle facts and replayed by `Read`
  with no second file or read path. Summaries carry `graph_version` from the
  first event. Older schema logs stay readable and simply have no values.
- Artifacts (F3.5 T1) live in `<run>/artifacts/<sha256-hex>`: the directory is
  created lazily (0700), files are 0600, written to `.tmp-*`, synced, then
  renamed under the writer's lock, then the directory is synced (a failed sync
  removes the file and fails the stream; creating `artifacts/` syncs the run
  directory); a duplicate in the run is discarded, not renamed over. Caps (64 MiB per artifact, 256 MiB per run) truncate and
  report `Omitted`; no event is emitted here and the runtime never imports this
  writer (T3 wires it through a consumer-owned port). `.tmp-*` orphans are never
  listed. Readers use Lstat on both levels, `os.SameFile` after open and hash the
  whole file before returning a handle (on Windows SameFile only narrows the
  swap window; the hash catches content swaps, see `OpenArtifact`). Use one
  `*Artifacts` per run: its budget is per value,
  and the artifacts already stored count towards it. A stream is closed by `Finish`
  or `Abort`; `Abort` after `Finish` is a no-op; prune and `directoryBytes` already cover
  the subdirectory, so there is no second retention path.
- Value files and the manifest exist only for a writer made by
  `NewResumableWriter`. Graph inputs, then the manifest that names them, are
  written with the run directory before the log, so a run without its manifest
  never stores an event. Values are complete and **not redacted**: never list,
  export, serve or log them. `KeepValue` returns only after sync and rename, so a
  `value_ref` never names a file a crash can lose. `ReadValue` verifies the hash
  and reports missing or corrupt; it never repairs. `ReadManifest` checks form,
  version and run ID; the caller validates each setting like a flag. A new manifest
  field needs a new format version, because the reader refuses unknown fields.
  A field that is off by default may be written only by the new format, so that
  a run without it keeps the old one (`keep_check_output`, format 2, ADR-0099).
- The owned-process record (ADR-0083) is a crash aid, never run state: derive no
  status from it. Only `Writer.RecordProcesses` creates one. A record without
  entries says that the run started nothing, so whoever switches it on passes it
  every Shell, agent CLI and command Gate process of the run
  (`cmd/tarmind/processrecord.go`); mutating Git helpers of worktree isolation included.
  Rules:
  - A line is written only under the run lock. `Writer.fail` ends the record
    (`incomplete`) before it releases the lock; after that `Close` takes the lock
    again, for at most about 2 s, and changes nothing if it does not get it or if
    the file grew meanwhile.
  - Recording never fails a run and never returns an error. It stops for good at
    the first failed write, a failed log or 3 MiB of entries, and prints at most one
    line per run. That line carries no path: only the reason and the system error.
  - A stderr that nobody reads must never hold a run. The line is written by one
    goroutine per record, started by `notify`; `Writer.Close` waits `noticeWait`
    for it, without `mu` and without the run lock, then gives up. A blocked write
    can outlive `Close` and ends with the process. Never write `warnings` on the
    caller's goroutine.
  - `closed` is written only after this writer's own `runner` line and, if recording
    stopped, its `incomplete` line; otherwise it would describe another runner or
    hide the gap.
  - `open` counts announced processes whether or not their lines were written. The
    file is removed only when each of them called `Ended`; the answer of
    `Tree.Empty` alone does not count. Never call that check under `mu`.
  - Only the file this writer created, or joined as a resumed runner, is removed
    or appended to (`os.SameFile`).
  - A resumed runner (`continueIn`) writes its `runner` line before `run_resumed`,
    continues the entry numbers and closes a torn line first. At close the file
    also stays while an earlier segment may have left something (`keep`); no
    process is looked at. A runner that cannot join never removes the file: if
    its line cannot be written it tries a bare `runner` line (the last 19 bytes
    of the cap are kept for it), and if that fails too it leaves the file as it
    is, says so once on stderr and writes nothing more.
  - `processLine` lists every field the file may hold. Do not add argv, executable
    names, environment, paths or output.
  - The reader treats the file as hostile: no symlink or FIFO, at most 4 MiB, a
    started pid from 2 and a runner pid from 1, both at most 32 bits. A line it
    cannot use makes the segment incomplete and is never an error.
  - A later command writes only `resolved` lines, through `LockedRecord`: under
    the run lock (never `Reopen`, which refuses finished runs), only to the file it
    read, on a line of its own, within 4 MiB. `leaked` does not settle an entry,
    and the last `resolved` line of an entry wins.
  - Windows writes no file; `Processes` is nil there, and nil is valid.

The active contract is `docs/features/F2.9-run-store.md` and
`docs/adr/0019-local-run-store-and-loopback-api.md`. Read
`docs/features/F0.6-event-model.md` and
`docs/adr/0006-event-model-contract.md` when changing replay or event
identity. The store was introduced as a minimal JSONL slice; later SQLite,
indexing, retention and resume are separate roadmap work. A change to the
durable file format or fsync guarantee needs a feature spec and ADR under
the root policy.

## Choose regression tests

- File layout, permissions, IDs, exclusive creation, sync order and fault
  latching: `store_test.go`.
- Who can read a new store on Windows, and that an existing one is not changed:
  `storedir_windows_test.go` (`internal/privatedir` creates the directory).
- Round trip, incomplete/corrupt logs, ordering and list behavior:
  `store_test.go`. Snapshot trust, damage, rewrite and the 5,000-run budget:
  `snapshot_test.go`, `list_bench_test.go`. Retention selection, safety rules
  and failure handling: `prune_test.go`; a log held open on Windows (a real
  sharing violation, `//go:build windows`): `prune_windows_test.go`.
- Opt-in history, CLI replay, killed runs, secret refusal and persistence
  errors: `cmd/tarmind/store_test.go`. Real `kill -9` across processes and
  the run lock as seen by another process: `cmd/tarmind/crash_test.go`.
- Served-run persistence, corrupt lists and storage failure delivery:
  `cmd/tarmind/serve_test.go`, `internal/api/server_test.go`.
- Owned-process record: `process_record_test.go` (lines, failures, cap, content),
  `process_close_test.go` (run lock, removal, `closed`, prune), `process_read_test.go`
  (untrusted input), `process_windows_test.go`; every write of the fixture in
  `process_fixture_test.go` fails the test if the run lock is free. Export:
  `cmd/tarmind/export_process_record_test.go`. Locked record and `resolved`
  lines: `process_resolve_test.go`. A resumed run's record:
  `process_reopen_test.go`.
- Value files (types, corruption, links, modes) and manifest (round trip, refusals,
  creation order, prune): `value_file_test.go`, `manifest_test.go`.
- Artifact listing states and lookup by id: `artifact_list_test.go`. Verified
  read of the content (F3.7b): `artifact_content_test.go`.
- Reopen, refusals, torn tail, reopened writer and resume count:
  `reopen_test.go`, `cmd/tarmind/runs_resume_count_test.go`. A resume during a
  read: `read_log_test.go`.
- Artifact layout, caps, dedupe, read states, symlink refusal and prune with
  artifacts: `artifact_test.go`; a Windows junction in place of `artifacts/`:
  `artifact_windows_test.go`.

Run `go test ./internal/store/...` before `make check`. For changes to the
collector-to-store handoff, also run focused `internal/events`, runtime, CLI
and API tests. Update this guide when a named owner or contract changes.
