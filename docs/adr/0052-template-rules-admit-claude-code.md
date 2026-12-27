# ADR-0052 - Template safety rules admit the Claude Code adapter

**Status:** accepted (owner decision, 2026-11-29)
**Date:** 2026-11-29
**Amended by:** [ADR-0089](0089-agent-templates-name-no-agent.md) (2026-12-27): templates name no adapter and no environment
reference, and `fix-issue-claude` is removed.
**Amends:** F2.12 requirement 6, rules S3 and S7 (`docs/features/F2.12-graph-templates.md`)
**Related:** ADR-0051 (Claude Code adapter), F1.2b plan step 9

## Context

F2.12 bundles graph templates and holds every template to safety rules S1-S7, enforced by
`cmd/agentplane/templates_test.go`. Two rules were written when Codex was the only agent adapter:

- S7: at most one agent node, its `adapter` is `codex`, every `loop.max_attempts` is explicit and at most 3.
- S3: no agent node sets `environment_refs` or `context_refs`.

F1.2b (ADR-0051) adds the `claude` adapter, and its plan (step 9) asks for a template graph. Under S7 no
Claude template is possible. Under S3 a Claude template could not run either: Claude Code authenticates only
through `ANTHROPIC_API_KEY` named in `environment_refs` (ADR-0051 D6), and the adapter forwards no ambient
environment.

## Decision

1. **S7** allows `adapter: codex` or `adapter: claude`. The other parts of S7 are unchanged: at most one agent
   node per template, every `loop.max_attempts` explicit and at most 3.
2. **S3** keeps forbidding `context_refs` on every agent node and `environment_refs` on every agent node, with
   one exception: an agent node with `adapter: claude` may set `environment_refs` to exactly
   `[ANTHROPIC_API_KEY]`. Any other list (another name, an extra name, the same list on a Codex node) still
   breaks S3. The template names the variable; its value never appears in a template (S6 is unchanged).
3. A requirement id `claude` joins `git` and `codex` in the template index's allowed `requires`. The desktop
   picker shows the same "Agent nodes run only through `agentplane run`" notice for `claude` as for `codex`.
4. The first Claude template is `fix-issue-claude`: the `fix-issue` domain template with the `claude` adapter
   and the one allowed environment reference. It follows every other template rule unchanged (a person approves
   the start, the agent runs in a bounded loop with a `reported_file_scope` gate, a person reviews the output,
   the shell node only prints).

## Alternatives considered

### Keep S3; the person adds the reference by hand

Pros:

- Only S7 changes; templates still name no environment variable at all.

Cons:

- The template does not run after filling its `FILL` value, unlike every other agent template; the missing
  line is not marked as a placeholder, so the failure shows only at run time.

### Allow any `environment_refs` on Claude nodes

Pros:

- Simpler checker.

Cons:

- A template could then forward arbitrary variables (tokens, cloud credentials) to a model process. The rule
  exists to prevent exactly that.

## Consequences

### Positive

- Claude Code has a bundled, ready-to-fill template with the same approval and scope shape as the Codex ones.
- The exception is as narrow as the adapter's one authentication path.

### Negative / trade-offs

- Templates are no longer free of environment references. The allowed one is a name, not a value, and is the
  key the person must already provide for the adapter to run at all.
- The template is built on the Claude adapter's protocol, which is still unverified against the real CLI
  (ADR-0051, spike NOT RUN).

## Compatibility and migration

No graph schema, event, API or engine change. Existing templates are unchanged. The picker order gains one entry
after the four domain templates. The template index's `version` stays 1: `requires` already accepted a list of
ids, and clients show an unknown id's capability status as reported.

## Validation

`cmd/agentplane/templates_test.go` checks every template against the amended rules and keeps a negative fixture
for each new boundary (another name, an extra name, the reference on a Codex node, an unknown adapter). The
desktop template tests check the picker order, the bundled text and the notices.
