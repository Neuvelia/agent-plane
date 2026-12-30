# ADR-0001 - Graph YAML parsing contract

**Status:** accepted
**Date:** 2026-09-15

## Context

Graph definitions are a durable, Git-stored execution contract and are treated
as untrusted input. F0.1 needs a YAML implementation, an unknown-field policy,
and extension points for descriptive metadata and node-type-specific
configuration. These choices affect every future graph and parser consumer.

The Go standard library does not provide YAML support. The maintained YAML
organization publishes stable v3 releases and a v4 line that is still a
release candidate at the time of this decision.

## Decision

- Use `go.yaml.in/yaml/v3` as the single runtime dependency for YAML parsing and
  serialization, pinned by Go modules.
- Accept exactly one YAML document per graph definition.
- Require `schema_version` to be a YAML integer. Reject non-integer scalar
  forms and reject every integer other than `0` with typed, inspectable
  errors.
- Decode schema v0 with `Decoder.KnownFields(true)` so unknown fields fail at
  typed schema boundaries.
- Allow arbitrary keys only within `metadata` and node `config`, the two
  explicit extension mappings.
- Keep YAML-library types out of AgentPlane's exported graph package API.
- Preserve edge, graph-input-binding, and graph-output references as named
  strings. F0.1 does not parse or validate reference semantics.
- Treat configuration scalars as inert data. Parsing performs no command or
  template execution, environment expansion, secret resolution, filesystem
  access, or network access.

## Alternatives considered

### `go.yaml.in/yaml/v4`

Pros:

- It is the upstream project's active development line.
- It offers structured load errors, configurable options, and resource-limit
  plugins.

Cons:

- Only release-candidate versions are available at the time of this decision.
- Adopting it would expose the initial public graph contract to pre-release API
  and formatting changes.

### Tolerate unknown fields

Pros:

- Newer producers could add fields without immediately breaking older
  consumers.

Cons:

- Misspelled execution fields could be silently ignored.
- A graph could parse successfully while expressing behavior different from
  what its author intended.

### Model every node configuration as a closed union

Pros:

- Every configuration field would be statically typed at the graph boundary.

Cons:

- F0.1 would need to define future node implementations prematurely.
- Adding a node type would require editing the base graph serialization union.

## Consequences

### Positive

- Authoring mistakes at stable schema boundaries fail early and
  deterministically.
- Metadata and node configuration can evolve without weakening the core graph
  contract.
- The parser API remains independent of the YAML implementation and can move
  to a stable v4 release later.
- Later semantic validation receives typed definitions and typed reference
  categories without F0.1 implementing F0.2 behavior.

### Negative / trade-offs

- v3 receives security fixes but not routine feature development.
- Diagnostic positions are primarily provided through wrapped YAML errors
  rather than an AgentPlane-specific source-location model.
- Strict schema evolution requires an explicit versioning or compatibility
  decision.
- The parser cannot determine whether an arbitrary opaque configuration value
  contains a secret.
- F0.1 does not add configurable YAML depth or alias limits.

## Compatibility and migration

Schema v0 is the first implemented graph contract, so no existing serialized
contract requires migration. The checked-in example graph conforms to v0.

A future move to YAML v4 must retain the `graph.Parse` and `graph.Marshal`
behavioral contracts, rerun round-trip and error tests, and document any
intentional diagnostic or formatting differences. YAML types must not leak
into consumers during that migration.

## Validation

Unit tests cover the minimal schema, the checked-in parallel example, all
declared value types, graph input bindings, strict unknown fields, missing and
unsupported versions, malformed and multi-document YAML, opaque extension
maps, inert strings, syntax-only semantic errors, serialization, and semantic
round trips. The repository gate is `make check`.

## Amendment 2026-12-26: bounded aliases and nesting

Implemented as recommended; owners may object in review.

**Why.** The parser reads the YAML tree itself (for located errors and to tell
`null` from absent) and follows aliases and merge keys while doing so. The
decoder's own limits do not cover those reads, and graph files are untrusted
input. This replaces the consequence "F0.1 does not add configurable YAML depth
or alias limits": the limits exist and are not configurable.

**Decision.** `graph.Parse` checks the whole document once, before any other
read of it:

- no value contains itself through an alias or merge key;
- values nest at most 200 deep, counted through aliases;
- the document with every alias expanded holds at most 100,000 values plus one
  per input byte, so a document without aliases never reaches this limit.

A breach is an ordinary parse error with the line. Merge keys and aliases within
the limits read as before. No graph schema or hash change.

## Amendment 2026-12-29: bounded text of aliases

**Status:** proposed; decision given by the owner on 2026-12-29 (#568, option A), confirmed by
merging.

**Why.** The limit on values does not count how long they are. The YAML library decodes some repeated text
again at every use, so the memory for reading a file could grow far beyond its size.

**Decision.** The same check also adds up the text of all scalar values and written tags, with every alias
expanded (binary data counts in its Base64 form, a tag in its full form). The total may be at most 8 MB plus two
bytes per input byte. The second part covers all text that is written out, also escapes that are longer as text
than as written, so values written out never reach this limit. A second YAML document is refused without expanding
its aliases. The limit is not configurable.

**Consequence.** A file that was accepted before is refused when its aliases repeat more than about 8 MB of
text, also plain text, which costs little memory today: one rule that does not depend on the library is easier
to explain and to keep. The error names the line. No graph schema or hash change.

**Alternatives.** Refusing `!!binary` everywhere, or only as a mapping key: narrower, but tied to what
the library copies today.

## Amendment 2026-12-30: repeated keys and `%TAG`

**Status:** proposed; the owner accepted limits of the same kind as in the amendment above, confirmed by
merging.

**Why.** For two things the memory needed to read a file grows far faster than the file: the errors
about repeated keys, and the text a `%TAG` directive stands for. The YAML library builds both before the
limits above can apply.

**Decision.**

- A `%TAG` directive is refused, in every document of the file. The check reads the bytes (UTF-8, or
  UTF-16 with a byte order mark) before the library does. A directive is a line that starts with `%TAG`
  and is followed, after only blank, comment and directive lines, by a `---` line. A line of text that
  only starts like a directive stays accepted. `%YAML` stays accepted. The same check guards
  `graph import`.
- Every pair of equal keys in one mapping counts, again at every use of the mapping through an alias or
  merge key. Above 100 the file is refused before it is decoded, with one error on the line of the first
  repeated key. Keys are equal as the library compares them: same kind of node and same text (for an
  alias, the name of its anchor), whatever the tag or quoting. Up to the limit the errors, their lines and
  columns are those of the library, as before. The limit is not configurable.

**Consequence.** A graph has no use for `%TAG`: tags can be written in full. A file that used one and was
accepted before is refused; a stored run of it cannot be resumed, and its export carries a warning and no
node types. A file with more than 100 pairs of equal keys was refused before as well, unless they were in a
part that is never decoded.

**Alternatives.** A limit on the length of a `%TAG` prefix: it keeps a directive that no graph needs and
has to read the prefix the way the library does. Refusing at the first repeated key: it would change the
errors an author sees for an ordinary mistake.

## Amendment 2026-12-30: length of node IDs

**Status:** proposed; decision given by the owner on 2026-12-30, confirmed by merging.

**Why.** A node ID is repeated in diagnostics, events and references, and had no length limit.

**Decision.** A node ID has at most 128 characters. The identifier grammar is ASCII, so this is also a
limit in bytes. Parsing is unchanged: validation reports `E_NODE_ID_TOO_LONG`, which blocks a run like any
error. The graph editor's add and rename and `graph import` refuse such an ID. Other names get no limit; they
are only shortened where diagnostics and errors show them (`docs/graph-spec.md`). A stored run whose own graph
is no longer accepted cannot be resumed, and the refusal says to start a new run.

**Consequence.** A graph with a longer node ID was valid before and is now refused. It can be repaired by
renaming the node, on the canvas or in the text. A stored run of such a graph can still be listed, shown and
exported, but not resumed. Events keep accepting longer IDs, so stored logs still read. For node IDs this
supersedes the allowance of ADR-0015 for IDs that are not enrolled as units. No graph schema or hash
change.

