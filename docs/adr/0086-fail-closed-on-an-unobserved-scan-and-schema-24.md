# ADR-0086 - Fail closed on an unobserved scan window; event schema 24 for the widened policy_violation

**Status:** accepted (owner, 2026-12-23: decisions 1 = A and 2 = A on #448)
**Date:** 2026-12-23
**Feature:** F3.9 (F3.9a follow-ups after T6, #448)
**Amends:** [ADR-0029](0029-secret-references-and-execution-policy.md) (its amendment "Secret violations and their
attribution", item 1, said "no schema bump"); applies the version rule of
[ADR-0027](0027-durable-run-state.md) decision 3
**Related:** [ADR-0061](0061-executor-abandoned-for-every-cancel-cause.md) (schema 17 widened a closed reason
vocabulary the same way), [ADR-0085](0085-windows-scope-root-in-policy-events.md) (a validation widening that kept the
schema number; the owner chose differently here)

## Context

The F3.8 scan window (ADR-0029, "Workspace scan wiring") observes a node run's workspace through Git: one capture
before the first attempt and one scan after the last. F3.9a T6b reads the same window for the execution policy: a red
`secret_in_workspace` result is a `policy_violation` of permission `secrets`, and a Shell node whose `paths.write` the
run detects records its out-of-scope writes.

The review of #436 found two gaps (#448):

1. **Fail-open.** When the window cannot be read (no Git evidence, a failing scan, no scanner configured), the secret
   check is green with reason `secret_scan_unobserved`, so enforce mode never blocks the node. F3.9 requirement 10
   says enforce fails closed. In audit mode a write-only Shell node with an unread window gets no event at all.
2. **A closed vocabulary widened without a schema bump.** #436 added the permission value `secrets` to
   `policy_violation` inside event schema 14. Earlier widenings of a closed vocabulary bumped the schema (15 added
   the `gate_check` kind `test_command`, 17 widened the `executor_abandoned` reasons), so a reader could tell from the
   version alone whether it understands a log.

## Decision

1. **Enforce blocks an unobserved window (decision 1 = A).** A node run whose scan window was opened because it holds a
   secret grant or a detected `paths.write`, and that could not be read, is blocked in enforce mode through the T6
   violation path: a `policy_violation` with `outcome: blocked` and `reason: scan_unobserved`, a red `execution_policy`
   Check Result with the same reason, and failure kind `policy_blocked`. The node's outputs are not accepted, its unit
   is not integrated, and a loop gets no retry (as for a secret block, ADR-0029 amendment item 2). Enforce mode never
   detects `paths.write` (it is `unenforceable` there and the node fails preflight), so the block always names the
   permission `secrets`.
2. **Audit records it.** The F3.8 secret check stays exactly as before (green, `secret_scan_unobserved`, with the
   unavailable reference that says why). In addition the window is recorded as a `policy_violation` with
   `outcome: recorded` and `reason: scan_unobserved`, one per permission the window was opened for: `secrets` for a
   granted node, `paths_write` for a node whose writes the run detects. The node's outcome is unchanged.
3. **Vocabulary shape (the minimal one).** One new reason value, `scan_unobserved`, in the closed `policy_violation`
   reason list. It pairs only with `secrets` or `paths_write`, the two permissions a scan window observes; `secrets`
   pairs with `secret_in_workspace` or `scan_unobserved`. The violation carries no evidence (an empty list): nothing
   was observed, and the reason why lives only in the secret check's closed reference reason
   (`git_evidence_unavailable`, `observation_failed`, `scanner_not_configured`, or a workspace reason), never in free
   text. The red `execution_policy` Check Result has its one placeholder evidence entry and `secrets` as its checked
   input, as for any violation without evidence. No new field, event type or failure kind.
4. **Event schema 24 (decision 2 = A).** `events.SchemaVersion` becomes 24 (`events.SchemaPolicySecrets`). A reader
   accepts the permission value `secrets` and the reason `scan_unobserved` only in a log stamped 24 or later; a log
   stamped 14 to 23 that holds either is rejected, and a reader of schema 23 or older reports a schema 24 log as
   unsupported (ADR-0027 decision 3). Every other schema 14 value stays readable at every schema from 14. The store
   gains the fixture `internal/store/testdata/schemas/v24.jsonl`.
5. **Attribution and the safety net are unchanged.** In a shared workspace the window is the whole work tree, as
   ADR-0029 amendment item 3 decided. The coordinator's safety net that closes a window the worker left open
   (`scan_not_completed`, also used when a resumable run loses its log) still records only the green secret check:
   it runs after the node's outcome is settled, so it cannot block, and it is not expected to fire.

**Amendment 2026-12-29 (#455 decision 2 = A).** Decision 5 changes for the safety net: a window closed unread after its
node ended, failed or cancelled, also records its `scan_unobserved` violations, `recorded` in audit mode and `blocked`
in enforce mode. This includes a loop cancelled before its retry because a sibling failed, and a loop whose next attempt
could not begin. The violation follows `node_finished`. The settled state and failure kind stay and no
`execution_policy` check is added, so `blocked` here does not mean that the violation is why the node failed. A node the
policy had already blocked gets no second violation, and a cancelled or interrupted run records nothing. The event
vocabulary and schema do not change.

**Amendment 2026-12-29 (#455 decision 1 = A; decided in chat on 2026-12-29, confirmed by merging).** Enforce preflight
refuses a node that holds a secret when it can already see that the scan window will not open: the node has no
`isolation: worktree` and its cwd is not the root of a Git work tree with a commit, or that work tree has a submodule or
an unresolved merge, or the machine has no Git evidence (Windows). The diagnostics are the existing `policy_unenforceable`, at `nodes.<id>.config.secret_env` and with the
remedy, and `secret_policy_denied`. Nothing starts, no secret is read and no event is written. The check extends the Git
answer the permissions report already takes once per run with one listing of the index; it reads no file, because a full
snapshot would double the cost of the window. Decision 1 therefore stays as the fallback for an untracked nested
repository, an unreadable file and a window that becomes unreadable later. A node a resume keeps is not checked. The
report's schema and the event schema do not change. Audit mode still refuses nothing, but uses the same Git answer:
`paths.write` in a repository with a submodule or an unresolved merge is now `unobserved` and records no violation;
before, it was `detected` with a recorded `scan_unobserved`. The answer is taken once, before the run: a merge that an
earlier node resolves does not make later writes `detected`.
Consequence: a graph whose earlier node creates the repository in which a later node uses a secret is refused in enforce
mode.

## Alternatives considered

### B: enforce only, audit unchanged (#448 decision 1)

Pros:

- No new audit event; smaller trace change.

Cons:

- Audit keeps missing a write-only Shell node whose window failed, so audit mode cannot show what enforce would
  block. Rejected by the owner.

### C: keep the fail-open behaviour and record a divergence

Cons:

- Contradicts requirement 10. Rejected by the owner.

### Keep `secrets` in schema 14 and document the exception (#448 decision 2 = B)

Pros:

- No schema bump; ADR-0085 took this route for `scope_root`.

Cons:

- A binary older than #436 rejects such a log as an invalid event rather than as a newer schema, and the store's
  version rule stops being uniform. Rejected by the owner.

### Carry the unobserved reason as violation evidence

Cons:

- `policy_violation.evidence` holds paths, and the `execution_policy` Check Result maps evidence to `path`. A reason
  string there would be a second free-text channel. The secret check already carries the closed reason.

## Consequences

### Positive

- Enforce mode no longer passes a granted node whose workspace nobody could observe.
- Audit mode shows every node enforce would block for this reason.
- The store's version rule is uniform again: every closed-vocabulary widening has its own schema number.

### Negative / trade-offs

- **An enforce run with secrets now needs an observable workspace.** A granted node whose cwd is not the root of a
  Git work tree with a commit (a subdirectory, a directory outside Git, Windows) runs and is then blocked. Since the
  amendment of 2026-12-29 (#455 decision 1) preflight refuses these cases before anything runs. The fix is to run the
  node at a work tree root or under `isolation: worktree`, or to use audit mode.
- A graph with secrets and no `policy` (audit, `policy_evaluated` since F3.9a T4) records one `scan_unobserved`
  violation per granted node run whose window could not be read, for example in a directory outside Git.
- Every event is now stamped 24, so goldens and desktop fixtures that record a run change their schema number.

## Compatibility and migration

- Graphs: unchanged. A graph with neither a policy nor secrets opens no window and emits no policy event; its event
  stream differs from before only in the schema number.
- Stored runs: logs stamped 14 to 23 read as before. A log stamped 14 to 23 that holds `permission: secrets` could only
  come from a development build of `main` between #436 and this change (both 2026-12-23); such a run is now rejected
  as an invalid log. No release wrote one.
- Older binaries report a schema 24 log as unsupported instead of as an invalid event.
- Desktop: the renderer does not read `policy_violation`; only its recorded fixtures change.

## Validation

- `internal/runtime/policy_unobserved_test.go`: enforce with an unreadable window (fake scan port: no Git evidence at
  Begin or Scan, a failing scanner, no scanner) blocks the node; a clean window does not; audit records the window for
  a granted and a write-only node; no secret value reaches the trace; a graph with neither policy nor secrets is
  untouched (criterion F3.9-AC12).
- `internal/domain/events/policy_test.go::TestSchema24PolicyValuesAreReadOnlyFromSchema24` and the store fixture
  round trip (criterion F3.9-AC13).
