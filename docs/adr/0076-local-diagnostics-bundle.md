# ADR-0076 - Local diagnostics bundle: an allowlisted JSON file written by a CLI command

**Status:** accepted (decided in chat on 2026-12-29, confirmed by merging)
**Date:** 2026-12-17

## Context

F3.11 asks for a way to report runner problems "without sending repo code": a health report, a redacted
diagnostic bundle and a self-test command. Roadmap criterion F3.11-AC1 says the bundle contains neither repo
contents nor secrets by default.

Verified facts that bound the decision:

- The capability report already exists (ADR-0025, `internal/capability/capability.go`, `GET /capabilities`
  in `internal/api/server.go:238`). Its DTO never contains a path, an environment value, error text or raw
  probe output.
- `agentplane self-check` exists (`cmd/agentplane/selfcheck.go:57`, F2.11a) and persists nothing.
- The store is JSONL under `<store>/<run_id>/` with a `store.json` format marker (ADR-0027,
  `internal/store/format.go:28`). `store.Store.List` returns `Summary` values
  (`internal/store/store.go:120`), and `Summary` carries fields that must not leave the machine
  (`GraphID`, `RepoName`, `RepoBranch`, `Error` text).
- The desktop "Copy diagnostics" action copies versions and counts only
  (`desktop/src/ui/dialogs.tsx:158`).
- There is no diagnostic bundle; F2.15 (desktop self-check) and F2.16 (version check) are deferred.

A diagnostic file is easy to make safe by choosing what goes in, and hard to make safe by scrubbing what was
copied. The choice is durable because users will attach these files to public issues.

## Decision

1. **Command.** `agentplane diagnostics [--output FILE] [--store-dir DIR] [--json]` writes one JSON document.
   A "bundle" is a single file in v1, not an archive. Without `--output` the document goes to stdout.
   With `--json` and no `--output` the command envelope carries it as `diagnostics_bundle`, because
   `diagnostics` already names the envelope's graph diagnostics (`cmd/agentplane/json.go:76`).
   Reason: no archive dependency, and a person can read the whole file before sharing it.
2. **Contents are an allowlist.** The document has a `diagnostics_version` and only these sections:
   `generated_at` (UTC), runtime version and build (`version.String()`, Go version, GOOS and GOARCH only), OS
   and architecture, the capability report in the ADR-0025 shape (see decision 8), the self-check result (pass or fail
   and a closed reason code from `run_not_succeeded`, `retry_not_observed`, `internal`), store health (run
   counts by status, interrupted count, unreadable run count, total size in bytes, store format), the schema
   versions present in the store (min and max), and the last 20 runs (fixed in v1) reduced to run id, status,
   start and finish times, duration, graph version hash and error **codes** (`failure_kind` when it is a known
   `run.FailureKind`, `reason` when `events.ValidReason` accepts it; otherwise omitted). The log is
   untrusted, so a status outside the known set is emitted as `unknown` and a graph version hash that does not
   match `sha256-v0:` plus 64 lowercase hex digits is omitted. A malformed `store.json` gives
   `store_format: null`. Nothing else is
   added. F3.11-AC1 holds by construction: a field that is not on the list cannot be emitted.
3. **Never included:** repository paths or names, file contents, graph files, event payload text, log
   chunks, recorded values, diffs, environment values or names, usernames and home paths, graph ids and repo
   ids. `Summary.GraphID`, `RepoName`, `RepoID`, `RepoBranch`, `RepoCommit` and `Error` are not copied, nor
   is anything from `values/`, `resume.json` (ADR-0070) or the owned-process record (ADR-0083). The
   ADR-0025 privacy rule extends to the bundle. A test plants a marker in each of these places and asserts
   none appears in the output.
4. **Local only.** The command writes a file or stdout. It performs no network call and uploads nothing.
5. **Desktop.** "Copy diagnostics" stays as it is. A desktop "Save diagnostics bundle" is a later task under
   F2.15.
6. **`workspaces prune`** is not part of F3.11; it is a follow-up of F3.1 (worktree recovery). F3.1 Q5
   carries a note.
7. **No event schema change.** Diagnostics are not execution transitions; the command emits no run event and
   writes nothing to the store. Because `Store.List` refreshes run snapshots, the command uses a read-only
   listing mode of `store.Store` (no layout change).

8. **The capability report is checked too.** A version a tool printed may carry any suffix that fits the
   ADR-0025 pattern, such as a host name, so the bundle keeps at most its first three dotted numbers (four would let an
   IP address through). IDs, kinds, statuses
   and reasons outside their sets are replaced. The ADR-0025 DTO does not change.

## Alternatives considered

### A zip archive with logs

Pros:

- Richer evidence for a maintainer; one file to attach.

Cons:

- Logs and event payloads contain repo text and can contain secrets; including them breaks F3.11-AC1.
- Needs an archive writer and a way to inspect before sharing.

### A redaction-based bundle (collect, then scrub)

Pros:

- More data for debugging.

Cons:

- Redaction is a deny list: one missed pattern leaks a secret or a path. AC1 cannot be proved, only hoped.
- Repo contents are not secrets in the redactor's sense and would pass through.

### An API route (`GET /diagnostics`) instead of a CLI command

Pros:

- The desktop could call it directly.

Cons:

- A new durable loopback API contract (AGENTS.md ADR rule) for a file that is mostly produced offline; the
  command works when `serve` is not running, which is exactly when support is needed.
- Can be added later on top of the same report model.

## Consequences

### Positive

- AC1 is proved by an allowlist and a marker test rather than by review.
- Reuses the capability report, self-check and store listing; no second detection path.
- Works with no server running.
- Placement follows the architecture test: report model and allowlist in `internal/app/diagnostics` (consumer-owned
  ports, no `os`, no import of `store` or `capability`), read-only listing in `internal/store`, wiring and file
  handling in `cmd/agentplane`. No `legacyLayers` entry is added.

### Negative / trade-offs

- Less evidence per bundle; a maintainer may ask for more and the person must provide it by hand.
- The allowlist needs a deliberate change for every new field, which is intended.

## Compatibility and migration

Additive: a new CLI command and a new JSON contract (`diagnostics_version` 1). No graph, event, store or API
change. A store written by a newer build is read as the existing code reads it (listed, never written).

## Validation

A privacy test plants the markers listed in the spec's acceptance criteria (F3.11-local-diagnostics.md) in a
fixture store and asserts the output contains none. A golden test pins the document shape. The architecture test
(`internal/archtest`, rule R4) shows that `internal/app/diagnostics` imports none of `os`, `os/exec`, `net` and
`net/http`. A wiring test with fake ports shows that, besides reading the store, the command calls only the
capability detector and the self-check. A test proves the store is byte-identical before and after.
