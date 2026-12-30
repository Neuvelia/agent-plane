# ADR-0085 - Windows drive paths in the policy scope root

**Status:** accepted (owner, 2026-12-22: accept Windows paths, keep the event schema number)
**Date:** 2026-12-22
**Feature:** F3.9 (#324)
**Related:** [ADR-0082](0082-workspace-isolation-on-windows.md) section 2a (accepted later the same day; the same path form for the
`workspace_*` events), [ADR-0074](0074-local-artifact-store-in-the-run-directory.md) (a validation change without a schema bump)

## Context

`policy_evaluated` records the absolute directory a node's `paths.write` patterns are anchored in (`scope_root`). Its
validation required a leading `/`, so on Windows, where the resolved root is `C:\...`, preflight refused the run with
`policy_record_unrepresentable`. This hit every graph with a policy and every graph that only uses secrets, in audit
mode too.

## Decision

1. `scope_root` accepts, besides the empty value and a POSIX absolute path, a Windows drive path: an ASCII letter,
   `:\`, then the rest with backslashes only. Drive-relative (`C:foo`), rooted without a drive (`\foo`), forward-slash
   (`C:/foo`), UNC and `\\?\` forms stay refused. The length, UTF-8 and control-character bounds are unchanged.
2. The check is lexical and the same on every OS, so a log written on Windows can be read on Linux and macOS.
3. The event schema number does not change. No type or field changes, and validation only accepts more than before.
4. The `workspace_*` paths keep requiring a leading `/`. On Windows that check is what stops an isolated node before
   it starts. Relaxing it before the rest of ADR-0082 exists would let the node run and fail only at integration.
   Their form and schema number stay with ADR-0082 (task W-T4).

## Alternatives considered

### Take the next event schema number

An older binary would report "unsupported schema" instead of a corrupt log, but for every log the new version writes,
on every OS, with or without a Windows path.

### Record an empty scope root on Windows

No contract change, but the trace would not say where the policy was anchored.

### Relax the shared check for all events

One rule instead of two, but it removes the stop described in decision 4.

## Consequences

- Runs with a policy or secrets pass this preflight step on Windows. What Windows can enforce is unchanged.
- A Windows runner directory on a network share (UNC) is still refused with `policy_record_unrepresentable`, whose
  hint speaks only of patterns and commands.

## Compatibility and migration

Logs without a Windows path are unchanged and stay readable by older binaries. An older binary reports a log that
holds a Windows `scope_root` as corrupt. Such logs could not be written before. Graph files, the store format and the
API are unchanged.

## Validation

ADR-0082 §2a supersedes the POSIX-only event test. `TestWorkspaceEventsRoundTripStrictly` and
`TestPolicyScopeRootAcceptsWindowsDrivePaths` in
`internal/domain/events` run on every OS. The policy tests of `internal/runtime` and `cmd/agentplane` listed in #324
must pass in the manual Windows job.
