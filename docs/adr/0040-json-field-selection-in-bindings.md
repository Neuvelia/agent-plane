# ADR-0040 - JSON field selection in data bindings

**Status:** accepted (owner, 2026-11-29: option B, the selected value recorded under a new event schema)
**Date:** 2026-11-26, accepted 2026-11-29
**Feature:** F2.3b (`docs/features/F2.3b-json-field-selection.md`); amends the F2.3 non-goal on transformations
**Closes:** issue #185 (owner decision Q17: a gap until an ADR decides)

## Context

Roadmap F2.3 scope is "simple 1:1 mapping, plus selecting a field from a JSON object". 1:1 mapping is
implemented. Selecting a field is not: F2.3 lists "transformations on an edge, expressions" as a non-goal and
sends complex transformation to a future Code node, but that wording does not name the roadmap item, and graph
schema v0 has no selector.

Facts that bind the decision (`docs/graph-spec.md`, ADR-0003):

- Each edge moves exactly one value from a declared output to a declared input.
- Declared port types and runtime value types must match exactly; no implicit coercion, including between JSON
  and scalar types. Types: five declared types including `json`.
- Binding references are typed strings; `schema_version: 0` is the only accepted version and the semantic hash
  (F0.6) covers edges, so a new field changes graph semantics and must be hashed.
- No code node exists in the roadmap catalog today (only mentioned as future in the reference docs).
- Data dependencies are the contract (AGENTS.md rule 4); no hidden dependencies.

The decision therefore changes graph semantics and likely the schema version: an ADR trigger.

## Decision

Option **B** (chosen by the owner on 2026-11-29): a minimal, declarative **JSON Pointer selector** on bindings,
introduced as graph schema v1 and gated by the version; expressions and transformations stay out of scope.

1. An edge and a graph-input binding may carry an optional `select: "<RFC 6901 JSON Pointer>"` (for example
   `/result/count`). Absent means today's 1:1 behavior.
2. The source port must be declared `json`. The target input must declare one of `string`, `number`, `boolean`,
   `json` (not `artifact_ref`). The selected value must match the target's declared type exactly (no coercion).
3. Static validation checks pointer grammar and the type pairing. Existence of the pointer cannot be known
   statically; a missing path or type mismatch at run time fails the **consumer** with a typed binding error
   naming edge, pointer and observed JSON type, before the consumer executes. It is never silently null.
4. The schema version becomes 1 only for graphs that use `select`; a graph that does not use it stays valid as
   v0 and keeps a byte-identical semantic hash. The reader accepts 0 and 1. Writers emit 1 only when needed.
5. The F2.3 Bindings panel offers a selector field only for `json` sources, validated by the engine so no
   pointer logic lives in TypeScript. Additive to the ADR-0020 vocabulary (`ops_version` stays 1):
   `add_edge`, `add_graph_input_binding`, `can_connect` and `list_connections` take an optional `select`, and
   `set_edge_select` (`from`, `to`, `select`; empty clears) sets it on an existing edge or graph input binding,
   named as `can_connect` names them. An edit that adds the first select raises `schema_version` to 1; one that
   removes the last select returns it to 0, so the file and its semantic version are what they were. A
   hand-written v1 graph without select keeps its version.
6. **Recorded values (owner decision: a new event schema).** The selected member is recorded as its own
   `value_recorded` event, from event schema **16** (`SchemaSelectedValue`; 15 is ADR-0044's): `select` carries
   the pointer, the event names the consumer node and node run (no attempt) and `port` is the consumer's input.
   It is emitted when the consumer's inputs resolve, before `node_ready`, and only when recording is on
   (ADR-0023). The source's whole value keeps its existing event. A reader below 16 rejects such a log as an
   unsupported schema instead of misreading the event as an output of the consumer. The alternative, an engine
   endpoint that applies the pointer to the recorded whole value, was not chosen: it would show a value the
   consumer may never have received (budget, truncation, redaction of the whole) and add a read path.
7. **Codes.** Static: `E_BINDING_SELECT_SCHEMA_VERSION`, `E_BINDING_SELECT_INVALID`,
   `E_BINDING_SELECT_SOURCE_TYPE`, `E_BINDING_SELECT_TARGET_TYPE` (location: the edge or binding index, path
   `edges[i].select` or `graph_input_bindings[i].select`). Run time, as the consumer's `binding` failure:
   `E_BINDING_SELECT_NOT_FOUND` and `E_BINDING_SELECT_TYPE_MISMATCH`. A pointer is at most 1024 bytes and 32
   reference tokens. The array index grammar is RFC 6901's (`0` or no leading zero; `-` never names an
   element). An empty `select` means no select.

## Alternatives considered

### A. Leave it to a future Code node (status quo, now named)

Pros: no schema change; keeps bindings trivially analyzable; matches the F2.3 non-goal wording.

Cons: no Code node exists or is scheduled; every JSON field extraction needs a Shell node with `jq` (a Shell
node, with command and environment concerns) for what the roadmap calls a simple mapping; the roadmap item stays
unmet.

### B. JSON Pointer `select` on bindings, schema v1 (recommended)

Pros: closes the roadmap sentence with the smallest possible mechanism; RFC 6901 is a standard with no
expression evaluation, so no new language; exact-type rule is preserved; hash and diff behavior stay clean.

Cons: schema version bump and a new reader branch; run-time-only existence errors; one more thing the edge
inspector and recorded values (ADR-0023) must explain (the recorded value is the selected value, with the pointer
shown).

### C. Dedicated built-in `select` node type

Pros: no binding change; a node is a visible step on the canvas.

Cons: adds a node type (descriptors, executor, canvas, events) for a one-line extraction; a node per field
clutters graphs; still changes the schema (new node type).

### D. Expression language in bindings (JSONPath, jq, CEL)

Pros: powerful.

Cons: an evaluation language, security and determinism surface, hard to type statically; contradicts the F2.3
non-goal. Rejected.

## Consequences

### Positive

- The roadmap F2.3 scope is met without a general transformation language.
- Static type checking remains exact; failures are typed and attributable.

### Negative / trade-offs

- First schema version bump since v0: parser, validator, hash, serializer, every reader of definitions and the
  desktop must handle two versions.
- A pointer can fail only at run time; the editor can only preview against recorded values.

## Compatibility and migration

- v0 graphs are unchanged in meaning and hash. A v0 reader (older build) rejects a v1 graph with the existing
  unsupported-version error; this is the intended gate.
- Events: event schema 16 (decision 6). The binding errors need no new event: they travel in the existing
  `binding` failure of the consumer (`node_finished` failed). Every run is stamped 16 from this change on; a
  graph without select produces the same events as before apart from that stamp.
- Run store and recorded values (ADR-0023, extended here): the value recorded for a selecting binding is the
  selected value, on the consumer, with the pointer in the event. The store needs no change beyond reading
  schema 16.

## Validation

F2.3b acceptance criteria (`docs/features/F2.3b-json-field-selection.md`): validator and hash tests, a run that
selects nested members, missing-path and wrong-type failures, v0 semantic version unchanged, the edit operations
and the renderer's architecture test. Implemented with F2.3b.
