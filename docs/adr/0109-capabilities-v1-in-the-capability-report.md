# ADR-0109 - Capabilities v1: streaming, structured output and usage in GET /capabilities

**Status:** accepted (owner, 2027-01-01)
**Date:** 2026-12-31
**Amends:** [ADR-0025](0025-capability-report.md) (the adapter row, additive within report version 1) and the
declared capabilities of the adapter specs F1.2b to F1.2g.

## Context

Issue 222 asks for the tri-state capability report to grow. `agent.CapabilityReport` already had `streaming` and
`usage_reporting`, but `GET /capabilities` dropped both, and nothing said what evidence a yes needs. Six adapters
declared streaming although no run of their real CLI is recorded, and the static checks of the Grok Build and
OpenCode spikes contradicted the assumed stream.

Decided by the owner (ticks on issue 222):

- D1 = A: the report grows only by streaming, structured output and usage. Not resume, not approvals.
- D3 = A: no `prepare` phase; MCP stays off.
- D4 = A: the existing `GET /capabilities` is extended; no new command.

Accepted by the owner on 2027-01-01: everything below that the three ticks do not say (the meaning of each
capability, the evidence rule, the field names, the report version and the value of each adapter).

## Decision

1. Each capability is a tri-state: yes, no or unknown. Unknown is the default, is absent from the JSON and is
   never read as yes or no.
2. Evidence rule. An adapter says yes only for what a recorded run of its real CLI has shown
   (`docs/validation/`), and no only for what its own code does not do. Anything else is unknown, including what
   only the vendor's documentation or a `--help` listing says.
3. Meanings:
   - streaming: the adapter delivers progress while the CLI runs;
   - structured output: the CLI is given a JSON Schema for its final answer and the answer is read from the
     CLI's structured result;
   - usage reporting: the adapter returns the usage of a call.
4. `agent.CapabilityReport` gains `structured_output`. An adapter row of `GET /capabilities` gains the optional
   booleans `streaming`, `structured_output` and `usage_reporting`, filled only on an `available` row. The report
   version stays 1. Detection starts no new process and the routes stay read-only.
5. Values:

   | Adapter | streaming | structured output | usage reporting |
   | --- | --- | --- | --- |
   | codex | yes | yes | no |
   | claude, grok | unknown | unknown | no |
   | cursor-agent, gemini, copilot, opencode | unknown | no | no |

   A recorded real run turns an unknown into a yes or a no, in the adapter's own change.
6. The conformance suite makes every registered CLI adapter state its three values, and checks each yes and no
   against a run of its fake CLI. That check is narrow: for streaming it counts the progress events once the call
   has returned, not that they arrived while the CLI ran, and for structured output it looks only for a schema
   argument on the command line, not that the answer is read from the structured result.

## Alternatives considered

### Keep the declared `streaming: true` of the six adapters

Pros: the adapters' parsers do forward records as they arrive, and no spec changes.

Cons: the report would tell the user that a CLI streams when only its documentation says so.

### A nested `capabilities` object, or a word ("yes", "no", "unknown") per capability

Pros: the group is visible; a word names the unknown.

Cons: the agent contract already uses an optional boolean with these names.

## Consequences

### Positive

- A client can show what an adapter offers, and can tell "no" from "not known".

### Negative / trade-offs

- `Detect` of claude, cursor-agent, gemini, grok, copilot and opencode no longer declares streaming. Nothing in
  the engine reads that flag, so execution does not change.
- The values are fixed per adapter, not measured per installed version.

## Compatibility and migration

The fields are additive; a client that does not know them ignores them. No graph, event or store change. The
desktop gets the three optional members in its types and shows nothing new.

## Validation

The conformance suite (`claimed capabilities`), `TestCapabilitiesV1AreTriState` and the golden response of
`GET /capabilities`.
