# ADR-0058 - Agent environment_refs must be redacted

**Status:** accepted (owner, 2026-11-30: option A, keep the rule; no HOME/PATH exemption, which stays an F3.9 policy question)
**Date:** 2026-11-30
**Amended by:** [ADR-0060](0060-serve-runs-start-configured-agent-adapters.md) (proposed 2026-12-03): decision 5 now holds for `serve`. Applies when ADR-0060 is accepted.
**Amends:** F1.2b (`docs/features/F1.2b-claude-code-adapter.md`, AC8); the `run` CLI contract of F1.2 (ADR-0010)
**Related:** ADR-0009 (Agent node contract), ADR-0029 (secret references), ADR-0051 D6 (Claude authentication)

## Context

An Agent node names variables in `config.environment_refs`; the adapter copies their values from the
runner's environment into the agent process. For Claude Code (ADR-0051 D6) this is the only authentication
path, so `ANTHROPIC_API_KEY` is always one of them; Codex graphs commonly name `HOME` or `CODEX_HOME`.
The agent process's output (progress text, the result summary, artifact references, recorded values and
diffs) reaches events, the run result and the run store. Only values named by `--redact-env` (and resolved
F3.8 secrets, which Agent nodes cannot use yet) are masked there. Before this decision a run that delivered
`ANTHROPIC_API_KEY` without `--redact-env ANTHROPIC_API_KEY` stored any echo of the key in clear text; the
docs asked the user to remember the flag. Review of PR #233 rated this major: a safety property that
depends on remembering a flag is not a default.

## Decision

1. `agentplane run` with at least one `--adapter` refuses to start, with a usage error (exit 2), when a
   variable that is **set** in its environment is named in any Agent node's `environment_refs` and not
   named by `--redact-env`. The error lists the missing names, sorted, and never a value. The check runs
   after graph validation and before any process starts.
2. The rule is generic: it applies to every Agent node and adapter (Codex and Claude Code today), not to
   one provider, and it is composed in the CLI (`cmd/agentplane/agentenv.go`); the adapters and the
   runtime are unchanged. `agent.EnvironmentRefs` exposes the node's names from the shared Agent config
   parser.
3. A name that is not set delivers nothing and needs no redaction (both adapters then fail the node
   before launch, as before). An empty value is accepted by `--redact-env` and redacts nothing.
4. Without `--adapter` no adapter receives the environment; the rule does not apply and the existing
   unregistered-adapter remedy is reported.
5. `serve` runs no Agent adapter (ADR-0019, the `serveRemedy` text), so it has nothing to check. When an
   adapter is added to `serve` (F2.14), the same rule must hold there; F2.14 owns that.
   *Amended by ADR-0060 (proposed, 2026-12-03):* `serve` registers adapters named by `--adapter`, and `POST /runs` applies this
   rule (422 with the sorted missing names, no run created); `serve` also redacts a fixed per-adapter list of provider variable names.

## Alternatives considered

### Alternative A: redact `environment_refs` values automatically

Pros:

- No new flag burden; nothing to forget.

Cons:

- Changes the runtime redaction set from an explicit list to an implicit one and needs the runtime to read
  the environment for Agent nodes (today only `--redact-env` and F3.8 secrets feed it). That is the F3.9
  Agent `secret_env` design space, not a fix inside F1.2b.

### Alternative B: exempt well-known non-secret names (`PATH`, `HOME`)

Pros:

- Redacting `HOME` masks every path under it in events, which hurts readability of Codex runs.

Cons:

- A list of "safe" names is a policy, and a wrong entry silently leaks; F3.9 (execution policy) owns
  such a list. Left for F3.9.

### Alternative C: keep documenting the flag

Rejected: it is the behavior the review found unsafe.

## Consequences

### Positive

- A run can no longer deliver a referenced variable to an agent without masking its value in the trace.
- The error is actionable: it names exactly the flags to add.

### Negative / trade-offs

- Codex graphs that name `HOME` and `PATH` now need `--redact-env HOME --redact-env PATH`. Redacting `HOME`
  masks paths below it in events and results (byte-substring redaction). This changes the documented
  Codex `run` invocation; Codex execution itself is unchanged.
- Existing scripts that call `run --adapter` with such graphs stop with exit 2 until they add the flags.

## Compatibility and migration

Graph schema, event schema, API and store formats are unchanged. Scripts add `--redact-env NAME` for each
set `environment_refs` name. The shipped example (`docs/examples/claude-agent.yaml`), template
(`.agents/templates/fix-issue-claude.yaml`), the Codex example header, the README and the F1.2b smoke
command were updated.

## Validation

`cmd/agentplane/agentenv_test.go`: the usage error for Claude and Codex names the set variable and neither
the unset one nor the value; a run with `--redact-env` proceeds; without `--adapter` the rule does not
apply; the shipped Claude graphs pass `--redact-env` for every ref.
