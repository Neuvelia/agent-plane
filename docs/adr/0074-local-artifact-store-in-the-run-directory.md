# ADR-0074 - Local artifact store in the run directory

**Status:** proposed
**Date:** 2026-12-17
**Features:** F3.5 (#200); keeps the F0.5 deferral of ADR-0045 (full Shell log as an artifact)
**Extends:** ADR-0019 (local run store), ADR-0027 (durable run state and retention)

## Context

The Shell executor keeps at most 1 MiB of stdout and of stderr (ADR-0045,
`internal/shell/capture.go:14`). Bytes past the limit are streamed as `log_chunk` events
but only within the ADR-0011 progress retention, so the complete log of a noisy node is
lost after the run. F0.5 deferred "keep the full log as an artifact" to F3.5, which had
no spec. The roadmap describes artifacts as large or structured results kept outside the
event log, announced by an event that holds a reference, not the blob.

Constraints: the event log is the only authoritative state (ADR-0027); events are
bounded (ADR-0011); stored command output may hold secrets, and redaction is
explicit-list only (ADR-0029, ADR-0058); the loopback API is token- and Host-checked
(ADR-0019); `runs prune` is the one retention mechanism (ADR-0027).

Owner decisions for #200: D1 = A (opt-in per run), D2 = A (pruned with the run),
D3 = A (write the spec now).

## Decision

1. **Persistence model.** Artifacts live inside the run's directory in the run store:
   `<store>/<run_id>/artifacts/<sha256-hex>`. Directory 0700, files 0600. A file is
   written to a temporary name, synced, then renamed; the announcing event is appended
   only after the rename. Durability, the run lock and `runs prune` therefore follow
   ADR-0027 with no second store.
2. **Identity.** Content-addressed within a run: the file name is the SHA-256 of the stored
   bytes and the artifact id is `sha256-<hex>`. No cross-run deduplication in v1.
3. **Event reference.** Each stored artifact is announced by a new event
   `artifact_recorded` carrying metadata only (artifact id, type, media type, size,
   sha256, stream, truncated, omitted bytes, redactions applied; the producer is the
   event envelope). It never carries content. It is a fact (synced, outside the progress
   retention). This is an event schema bump; the number is the next free one at
   implementation time and is not fixed here (17 is taken by open PR #285).
4. **Types.** The metadata `type` enum covers log, diff, json, report, patch and
   test_output. v1 produces only `log`. `attempt_diff` (ADR-0026) and `value_recorded`
   (ADR-0023) stay events; Agent `artifact_ref` values stay opaque (F1.1).
5. **Redaction before disk.** The stored log is fed from the redactor's output, the same
   bytes as the `log_chunk` events (F3.8 secret values, `--redact-env`). A secret
   split across chunk boundaries is handled by the redactor's held tail and the final
   flush; the artifact is finalized after the flush. Only configured secrets are masked.
6. **Opt-in (D1).** The full Shell log is kept only with `--keep-shell-logs` on `run` and
   `serve`, and with the desktop Settings -> Recording switch (off by default; applies at
   the next app start, as in ADR-0023). A notice is printed once per run or server start.
7. **No store, no flag.** `run --keep-shell-logs` without `--store-dir` is a usage error
   (exit 2, ADR-0007) before the run starts.
8. **Reading.** `GET /runs/{id}/artifacts/{artifact_id}` on the loopback API, under the
   existing bearer token and Host check. Ids are validated against the run's events and
   a strict pattern; the client never supplies a path. The body is `text/plain;
   charset=utf-8` (logs) or `application/octet-stream`, `Content-Disposition:
   attachment`, `nosniff`, never HTML. `GET /runs/{id}` lists artifacts additively with a
   state `available`, `missing` or `corrupt`. A missing or damaged file is shown as such
   and never crashes the inspector.
9. **Retention (D2).** An artifact is pruned together with its run by `runs prune`
   (ADR-0027). There is no separate age or size retention. `expired` is reserved for a
   future artifact-only policy; with this decision a deleted artifact reads `missing`.
10. **Bounds.** Proposal: 64 MiB per artifact and 256 MiB per run; over a cap the artifact is
    truncated and `truncated: true` is recorded, never dropped silently. The implementer
    may tune the values with a reason.

## Alternatives considered

### A. A separate artifact directory outside the run

Pros: artifacts could be managed on their own.
Cons: a second retention model and a second lock; `runs prune` and `max_total_bytes`
would have to learn about it; a run and its artifacts could drift apart. Rejected (D2:
one retention model).

### B. Blobs inside events

Pros: one file, trivially exportable.
Cons: breaks the event-size and per-run bounds of ADR-0011, bloats `events.jsonl`
that every reader parses (ADR-0027 listing cost), and puts possibly sensitive content
into the authoritative log. Rejected.

### C. A cross-run content-addressed store

Pros: deduplicates identical output across runs.
Cons: pruning one run must know whether another still references a blob (reference
counting or a garbage collector), which re-introduces cross-run state and locking that
ADR-0027 avoided. Rejected for v1; revisit with measurements and a new ADR.

### D. Keep the full log always (no opt-in)

Pros: no flag, the log is always there.
Cons: new files and stored command output for every run, a privacy and disk-use change
for existing users. Rejected (D1).

## Consequences

### Positive

- The complete log of a noisy Shell node survives the run when asked.
- No new database, no second store, no second retention; prune, lock and byte accounting
  already apply.
- The trace stays bounded and holds no blob.

### Negative / trade-offs

- A run can be much larger on disk (bounded by the caps).
- Stored output may hold an unconfigured or transformed secret; mitigated by opt-in and
  the notice, not removed.
- An event schema bump: an older build lists such a run as `unsupported`.
- A crash can leave an orphan file with no event; inert and removed with the run.
- Artifacts cannot outlive a run (no artifact-only retention).

## Compatibility and migration

Existing runs and graphs are unchanged. Without `--keep-shell-logs` no file and no event
is written. A binary that predates this ADR scans run directories for `events.jsonl`
only and ignores `artifacts/` (ADR-0027); it marks a run written with the new schema
`unsupported` and never modifies it. `store_format` is unchanged. The F0.5 capture
limit and ADR-0045 (declared ports fail on truncation) are unchanged.

## Validation

The F3.5 spec (`docs/features/F3.5-artifact-store-local.md`) acceptance criteria and
tests: restart read (F3.5-AC1), deleted and corrupted artifact (F3.5-AC2), redaction
across a chunk cut, caps, prune removing artifacts, `kill -9` leaving an unlisted
orphan, and the usage error without a store.
