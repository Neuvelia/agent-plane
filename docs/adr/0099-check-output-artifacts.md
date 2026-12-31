# ADR-0099 - Opt-in artifacts of the complete output of a test command check

**Status:** accepted (owner, 2026-12-31, #740 D5 = A)
**Date:** 2026-12-30
**Features:** F3.5a (#496)
**Extends:** ADR-0074 (a second producer of the local artifact store), ADR-0013 (the evidence of a Check Result stays bounded), ADR-0042 (`test_command`)
**Amends:** ADR-0070 (resume manifest format 2)

## Context

A Check Result keeps at most 8192 bytes of each command stream (ADR-0013). When
a test log is longer, the rest is lost, also with `--keep-shell-logs`, which
covers Shell nodes only (ADR-0074 decision 6). F3.5 reserved the artifact type
`test_output` in the closed type list of `artifact_recorded` (schema 18).

The owner decided in #496 (D1 = A) that a new derived entry under F3.5 gets an
opt-in `test_output` producer, that a spec comes first and names the flag, the
redaction and the size limits, and that the F1.5 divergence defers to it.
Everything below was proposed by the implementation; the owner accepted it on
2026-12-31 (#740 D5 = A).

## Decision

1. **Flag.** `--keep-check-output` on `run` and `serve`, off by default. `run`
   needs `--store-dir`, otherwise a usage error (exit 2) before any node starts.
   A notice is printed once per run or server start. No desktop switch yet.
2. **Producer.** The stdout and stderr of a `test_command` check of a loop. The
   `diff` command Gate and the other Gate kinds produce none. One artifact per
   stream that printed anything, type `test_output`, media type
   `text/plain; charset=utf-8`, announced by `artifact_recorded` before the
   node's `gate_check` or terminal event. No event schema bump.
3. **Which run of the check.** A check of an attempt carries that `attempt_id`.
   The baseline run (ADR-0067) is kept too and carries no `attempt_id`. The
   golden proof run is **not** kept: `artifact_recorded` has no field that would
   tell it apart from the baseline run of the same node run.
4. **Redaction, limits, failures.** The bytes written are the output of the same
   redactor that feeds the Check Result evidence, before the 8192-byte cut, so
   secret values split across reads are masked. The caps of ADR-0074 apply
   (64 MiB per artifact, 256 MiB per run, one budget shared with Shell logs). A
   cut is recorded as `truncated` with `omitted_bytes`; a failed write as
   `write_failed` with a warning. Neither changes the verdict, the evidence or
   the exit code.
5. **Reading.** The existing route serves `test_output` as `text/plain;
   charset=utf-8`, as for `log` (attachment, `nosniff`). ADR-0074 decision 8
   named plain text for logs only.
6. **Resume.** The flag is restored from the launch manifest. The field
   `keep_check_output` is written only when the flag is on, and then the manifest
   has `format_version` 2, so an older build refuses the resume as an
   unsupported version instead of dropping the flag. Without the flag the
   manifest is format 1 and byte-identical to before.

## Alternatives considered

### A. Extend `--keep-shell-logs` to checks

Pros: one flag.
Cons: changes what an existing opt-in stores on disk without the user asking.

### B. Larger evidence in the event log

Pros: no new files.
Cons: breaks the event bounds of ADR-0011 and ADR-0013.

### C. Keep the golden run too, with a new payload field

Pros: the complete log of a `check_unproven` proof.
Cons: an event schema bump for one rare run. It can be added later.

## Consequences

### Positive

- A long test log of an attempt or of the baseline survives the run when asked.
- No new store, route, retention or event schema.

### Negative / trade-offs

- Stored output may hold an unconfigured or transformed secret (as ADR-0074).
- The golden proof output stays bounded to the Check Result evidence.
- Checks and Shell logs share the per-run cap, so one can use up the room of the other.
- A resumable run started with the flag cannot be resumed by an older build.

## Compatibility and migration

Without the flag nothing changes: no file, no event, same manifest. No graph or
event schema change.

## Validation

The acceptance criteria and tests of `docs/features/F3.5a-check-output-artifacts.md`.
