# Graph Definition Schema v0 (and v1)

This document defines the YAML authoring contract implemented by feature F0.1.
Parsing produces typed Go structures but does not validate graph semantics.
Schema v1 (F2.3b, ADR-0040) differs from v0 only by the optional `select` on
edges and graph input bindings ("Selecting a JSON field" below); everything
else in this document applies to both.

## Goals

The graph format must be:

- deterministic to parse;
- human-readable and Git-friendly;
- versioned;
- explicit about inputs and outputs;
- explicit about data dependencies;
- independent from the future visual editor;
- free of embedded secrets;
- evolvable through schema versions.

## Non-goals for v0

- dynamic graph mutation;
- arbitrary expression language;
- visual ETL transformations;
- subgraphs;
- loops across nodes;
- cloud scheduling;
- organizational policies;
- implicit shared context.

## Top-level shape

YAML shape:

The following illustrates schema and binding syntax. It is not an executable
F0.5 data-passing example: strings such as `{{ inputs.message }}` are literal
Shell Node arguments, and bound inputs are not interpolated into commands.

```yaml
schema_version: 0
id: hello-parallel
name: Hello Parallel

metadata:
  description: Demonstrates two independent branches.

inputs:
  message:
    type: string
    required: true

nodes:
  left:
    type: shell
    inputs:
      message:
        type: string
    config:
      command: printf
      args: ["%s\\n", "{{ inputs.message }}"]
    outputs:
      stdout:
        type: string

  right:
    type: shell
    inputs:
      message:
        type: string
    config:
      command: printf
      args: ["%s\\n", "{{ inputs.message }}"]
    outputs:
      stdout:
        type: string

  merge:
    type: shell
    inputs:
      left_text:
        type: string
      right_text:
        type: string
    config:
      command: printf
      args: ["merge placeholder\\n"]
    outputs:
      stdout:
        type: string

edges:
  - from: left.outputs.stdout
    to: merge.inputs.left_text
  - from: right.outputs.stdout
    to: merge.inputs.right_text

graph_input_bindings:
  - from: inputs.message
    to: left.inputs.message
  - from: inputs.message
    to: right.inputs.message

outputs:
  result:
    from: merge.outputs.stdout
```

Schema v0 uses the binding reference syntax shown above. F0.1 preserves these
references as typed strings. F0.2 validates their grammar and referential
integrity after structural parsing; F0.3 resolves their runtime values.

The top-level `graph_input_bindings` field is optional so graphs without graph
inputs do not need to declare an empty list.

## Identifiers

### Graph ID

- required;
- unique in its repository namespace;
- stable across content edits;
- must follow the identifier grammar below.

### Node ID

- key under `nodes`;
- unique within the graph;
- at most 128 characters (the identifier grammar is ASCII, so also bytes);
- stable enough to appear in events and diagnostics;
- must not depend on visual position.

### Identifier grammar

Graph IDs, node IDs, graph input names, node input names, node output names,
and graph output names must begin with a lowercase ASCII letter. Remaining
characters may be lowercase ASCII letters, digits, hyphens, or underscores.
Dots are not permitted because they delimit references.

Only node IDs have a length limit. A longer one is the blocking diagnostic
`E_NODE_ID_TOO_LONG`; it is the one diagnostic whose `node_id` and `path` carry
the ID whole. The graph editor and `graph import` refuse such an ID.

Diagnostics, configuration errors, refused editor operations and the text of a
refused run or resume show a name
longer than 128 characters, of any kind, as its first 64 followed by `...`; the
`path` of a diagnostic stops at the collection that holds it. A `node_id` over
the limit is left out of other diagnostics, and a longer graph ID is shortened
in `graph_id`. Shorter names are shown whole. A node over the limit is in no list
of independent nodes and in no list of connections. Parse errors have their own
bounds, and the `node`, `edge` and `path` of a refused editor operation keep what
the operation named.

### Reference grammar

References use identifiers defined above and have exactly one of these forms:

```text
NODE.outputs.PORT
NODE.inputs.PORT
inputs.INPUT
```

The first form is used by edge sources and graph outputs, the second by edge
targets and graph-input-binding targets, and the third by graph-input-binding
sources.

## Types

Schema v0 keeps the value type system deliberately small.

Declared types:

```text
string
number
boolean
json
artifact_ref
```

Avoid designing a full programming language in v0.

## Node definition

Conceptual structure:

```yaml
nodes:
  NODE_ID:
    type: shell
    inputs:
      input_name:
        type: string
        required: true
    config: {}
    outputs:
      output_name:
        type: string
```

The stable graph layer should distinguish declared contracts from type-specific configuration.

`config` is an open mapping. The graph package preserves its nested YAML data
without interpreting strings, expanding environment variables, executing
commands, resolving templates, reading files, or accessing the network. A
node-type implementation may decode the mapping into a stricter type in a
later feature.

### Shell node configuration (F0.5)

For `type: shell`, F0.5 accepts this `config` shape:

```yaml
config:
  command: go
  args: ["test", "./..."]
  cwd: /path/to/workspace
  env_allowlist: ["HOME", "PATH"]
  env:
    CI: "true"
  input_env:
    source_text: SOURCE_TEXT
  stdout_json: false
```

`command` is a required nonempty executable name or path. `args` is an
optional list of literal strings, defaulting to empty. `cwd` is an optional
working directory; omission uses the runner's current directory. Bare
executable names are resolved using the runner's PATH before launch. The
command and arguments are never passed through a system shell and are not
interpolated. Bound node inputs do not alter command, args, or cwd.

A relative `cwd` is resolved against the runner process's current working
directory at execution time, not against the graph definition file. Authors
should use an absolute path when that execution context is not fixed.
`isolation` is an optional `none|worktree`; with `worktree` the rules for `cwd`
differ (see Workspace isolation, F3.1c).

The child environment starts empty (Go adds the platform-required
`SYSTEMROOT` value on Windows). `env_allowlist` copies only named,
currently present variables from the runner; `env` adds explicit string
values and wins on duplicate names. Both fields default to empty. Unknown
configuration fields, malformed types, and invalid environment names fail
execution before the process starts. Raw secrets must not be embedded in
graph configuration.

`input_env` is an optional explicit mapping from declared string node input
names to child environment variable names. A present resolved input is copied
as its literal string value; an absent optional input creates no variable.
A missing required mapped input, a value with the wrong runtime type, or a
string value containing NUL fails the node before process launch. The mapping
rejects undeclared or non-string ports, invalid or duplicate environment
names, and names that conflict with
`env` or `env_allowlist`. Name collisions are checked without regard to case
so the same graph behaves predictably on Windows. The mapping does not read
ambient graph inputs or evaluate expressions. Event log redaction remains an
explicit runtime option; mapping an input does not automatically mark its
value as a secret.

Shell nodes may declare `stdout` and `stderr` string outputs and an
`exit_code` number output. Only declared outputs are returned. With
`stdout_json: true`, they may also declare a `json` output of type `json`;
the entire stdout must then be one valid JSON value. No JSON is extracted
from surrounding text. Invalid JSON fails the node. Output port names outside
this set fail before process launch. The ordinary F0.4 output contract checks
declared types. A nonzero exit fails the node; captured process evidence is
available on the typed execution error, not as accepted graph outputs.
After the direct child exits, the executor allows one second for inherited
stdout/stderr pipes to drain. If another process keeps them open longer after
an otherwise successful direct-child exit, the node fails with an output error
and preserves any output captured before the deadline. A nonzero direct-child
exit remains an exit failure. This does not terminate that other process.

### Agent node configuration (F1.1 contract)

`type: agent` uses the existing schema-v0 `config` mapping. F1.1 implements
this convention through the provider-neutral Agent executor. For example:

```yaml
nodes:
  implement:
    type: agent
    inputs:
      task: {type: string, required: true}
    config:
      adapter: codex
      workspace: /absolute/path/to/repository
      allowed_paths: ["src/"]
      context_refs: ["docs/architecture.md"]
      environment_refs: ["CODEX_HOME"]
    outputs:
      summary: {type: string}
      changed_files: {type: json}
```

The `adapter` ID and absolute local `workspace` path are required. Exactly one
task source is required: a nonempty literal `config.task` or a declared string
`task` input resolved by a graph binding. Both sources or neither source fail
before adapter invocation. `allowed_paths`, `context_refs`, and
`environment_refs` are optional lists of nonempty strings; `isolation` is an
optional `none|worktree` (see Workspace isolation, F3.1). They identify
intent and references only; F1.1 does not expand them, read referenced files,
resolve secrets, or copy named environment variables into a child process.
Unknown Agent configuration fields and wrong types fail at the Agent executor
boundary. The generic graph validator does not yet interpret Agent config.

An Agent node may declare only these output ports: `summary` as `string`, and
`changed_files`, `artifacts`, `raw_metadata`, and `usage` as `json`.
`changed_files` is a JSON array of `{path, provenance}` records, with a
nonempty path and provenance `reported` or `observed`. `artifacts` is a JSON
array of `{ref, name?}` records with a nonempty opaque reference. Nil slices
omit their ports; explicit empty slices produce `[]`. `raw_metadata` accepts
any valid opaque provider JSON, including `null`; the core does not interpret
its contents. `usage` contains only known `input_tokens`, `output_tokens`,
`model_name`, `provider_cost`, and `currency` fields. Token counts are integers;
cost and currency are provider-reported strings. Reported zero remains zero;
absent usage omits the port, while a present empty usage record produces `{}`.
Unknown optional data yields no output value; authors must not mark a port
`required: true` unless their adapter guarantees it. The runtime rejects
missing required values and wrong types as it does for Shell nodes. Values
become graph data only through declared ports. Provider metadata and task
text are not included in F1.1 lifecycle event payloads.

`allowed_paths` is advisory in F1.1, not a sandbox or a changed-files check.
F1.4 adds a check over explicit reported paths; F1.8 adds Git-derived scope
enforcement. See ADR-0009 for the adapter and identity decisions.

### Installed Codex execution (F1.2)

CLI selection requires `--adapter codex --codex-bin /absolute/path/to/codex`.
For this real adapter, `environment_refs` resolves only the named present
variables; invalid names or missing values fail before launch. Authentication
is owned by Codex using explicit references such as HOME or CODEX_HOME.
No ambient environment is forwarded. `tarmind run` with any `--adapter`
refuses, with a usage error naming them, every variable set in its environment
that an Agent node's `environment_refs` names and `--redact-env` does not, for
every adapter (ADR-0058). Context references and allowed paths
enter stdin as advisory data; neither is automatically read or enforced.

Workspace must canonicalize to a non-bare initialized Git worktree root with
HEAD. Unresolved stages, submodules and unsupported filesystem entries fail.

Codex runs with `--sandbox workspace-write`, which limits where its commands write, not what they read: it can read any
file the user can. The adapter passes `--ignore-rules` when `codex exec --help` lists it, so saved execution rules
cannot take a command out of the sandbox; a CLI without the flag still runs with them. A change to a Git control file
during the run fails it with `codex_git` (ADR-0010, amendment 2026-12-26).
Git evidence compares index blob/mode/stage and working-file existence/mode/
content, including nonignored untracked files. Symlinks are hashed by link
text; symlink ancestors and unsafe paths fail. Unchanged baseline dirt is
omitted, further edits and index changes are included, and reverted edits
are omitted. Baseline paths remain in the after comparison even if newly
ignored. Initially ignored contents are not hashed; a bounded ignored-name/
directory-prefix inventory identifies newly exposed paths with unknown initial
state. Those transitions fail `codex_git` with no accepted outputs/evidence,
including new descendants beneath initially ignored directories. Establish
ignore rules before invocation and rerun. Keep other writers out of the
workspace during execution.

The final bounded JSON supplies summary and artifact references. Changed files
always come from Git with `observed` provenance. Known-empty changes are `[]`;
usage/raw metadata remain absent. Schema-2 `node_evidence` records adapter ID,
version and changes before successful `node_finished`, independently of graph
output declarations. Existing event shapes decode under schema 1 or 2;
`node_evidence` requires schema >=2. New F1.3 progress requires schema 3;
older schema 1/2 facts remain readable (ADR-0011). Failed invocations accept no outputs or
success evidence. See ADR-0010 for process ownership and protocol limits.

### Installed Claude Code execution (F1.2b)

`adapter: claude` is an existing `adapter` value; the schema is unchanged. CLI selection requires
`--adapter claude --claude-bin /absolute/path/to/claude`. Authentication is `ANTHROPIC_API_KEY` (ADR-0051 D6) or a
Claude account token `CLAUDE_CODE_OAUTH_TOKEN` created with `claude setup-token` (ADR-0081), which
must be named in `environment_refs` (and then in `--redact-env`, ADR-0058) or in `secret_env` (ADR-0101); naming both is refused, and naming the token
replaces `--bare` with `--setting-sources ""`. Until the spike verifies that flag, a node naming the token fails
with `claude_environment` when its workspace has `.claude/settings.json` or `.claude/settings.local.json`, or when
the token is set but empty (ADR-0081 D6). No ambient environment is forwarded. Bash is disabled
in v1: only the file tools Read, Edit, Write, Glob and Grep are enabled. Changed files come from Git with
`observed` provenance, as for Codex. The protocol, including every CLI flag the adapter passes and checks in `--help`, is ASSUMED until the spike
(`validation/F1.2b-claude-code-spike.md`) and smoke (`validation/F1.2b-claude-code-smoke.md`) run; both are
NOT RUN. See [examples/claude-agent.yaml](examples/claude-agent.yaml), the bundled template
`.agents/templates/fix-issue.yaml` with Claude Code chosen (ADR-0089) and ADR-0051.

```yaml
    config:
      adapter: claude
      workspace: /absolute/path/to/repository
      environment_refs: ["ANTHROPIC_API_KEY", "PATH"]
```

### Installed Cursor CLI execution (F1.2d)

`adapter: cursor-agent` is an existing `adapter` value; the schema is unchanged. CLI selection requires
`--adapter cursor-agent --cursor-agent-bin /absolute/path/to/cursor-agent` (the binary may be `agent`).
Authentication is `CURSOR_API_KEY`, which must be named in `environment_refs` (ADR-0053 D5) or `secret_env` (ADR-0101); no ambient
environment is forwarded. Shell and MCP are denied in v1: the adapter writes a private permission file that
allows only Read and Write. A workspace holding `.cursor/cli.json`, `.cursor/mcp.json`,
`.cursor/hooks.json`, `.cursor/sandbox.json`, `.claude/settings.json` or `.claude/settings.local.json` fails with
`cursor_workspace_config`. Changed files come from Git with `observed` provenance, as for Codex. The protocol
is an unconfirmed assumption until the spike (`validation/F1.2d-cursor-cli-spike.md`) and smoke
(`validation/F1.2d-cursor-cli-smoke.md`) run; both are NOT RUN. See
[examples/cursor-cli-agent.yaml](examples/cursor-cli-agent.yaml) and ADR-0053.

```yaml
    config:
      adapter: cursor-agent
      workspace: /absolute/path/to/repository
      environment_refs: ["CURSOR_API_KEY"]
```

### Installed Gemini CLI execution (F1.2c)

`adapter: gemini` is an existing `adapter` value; the schema is unchanged. CLI selection requires
`--adapter gemini --gemini-bin /absolute/path/to/gemini`. Authentication is `GEMINI_API_KEY`, which must be named in
`environment_refs` (ADR-0054 D3) or `secret_env` (ADR-0101); no ambient environment is forwarded. Shell and MCP are off in v1: the adapter writes a
private system settings file that allows only file tools. A workspace holding `.gemini/settings.json`, `.gemini/extensions`,
`.gemini/commands`, `.gemini/policies`, `.gemini/.env` or `.env` fails with `gemini_workspace_config`. The final assistant
message must be exactly one JSON object `{summary, artifacts}`. Changed files come from Git with `observed` provenance, as
for Codex. The protocol is an unconfirmed assumption until the spike (`validation/F1.2c-gemini-cli-spike.md`) and smoke
(`validation/F1.2c-gemini-cli-smoke.md`) run; both are NOT RUN. See
[examples/gemini-cli-agent.yaml](examples/gemini-cli-agent.yaml) and ADR-0054.

```yaml
    config:
      adapter: gemini
      workspace: /absolute/path/to/repository
      environment_refs: ["GEMINI_API_KEY"]
```

### Installed Grok Build execution (F1.2e)

`adapter: grok` is an existing `adapter` value; the schema is unchanged. CLI selection requires
`--adapter grok --grok-bin /absolute/path/to/grok`. Authentication is `XAI_API_KEY`, which must be named in
`environment_refs` (ADR-0055 D3; when set, also in `--redact-env`, ADR-0058) or `secret_env` (ADR-0101); no ambient environment is forwarded, and `HOME`,
`GROK_HOME`, `GROK_CONFIG_DIR` and the `GROK_CLAUDE_*_ENABLED` / `GROK_CURSOR_*_ENABLED` switches the adapter sets to
`false` are reserved. Only file tools are allowed (`Read`, `Edit`, `Write`, `Glob`, `Grep`);
any other tool fails the run with `grok_permissions`. A `.grok`, `.env`, `.mcp.json`, `.claude/settings.json`,
`.claude/settings.local.json`, `.cursor/hooks.json` or `.cursor/mcp.json` entry in the workspace or any parent directory
fails with `grok_workspace_config`. The result is the CLI's `--json-schema` structured output `{summary, artifacts}`.
Changed files come from Git with `observed` provenance. The protocol is an unconfirmed assumption until the spike
(`validation/F1.2e-grok-build-spike.md`) and smoke (`validation/F1.2e-grok-build-smoke.md`) run; both are NOT RUN. See
[examples/grok-build-agent.yaml](examples/grok-build-agent.yaml) and ADR-0055.

```yaml
    config:
      adapter: grok
      workspace: /absolute/path/to/repository
      environment_refs: ["XAI_API_KEY"]
```

### Installed GitHub Copilot CLI execution (F1.2f)

`adapter: copilot` is a value of the existing `adapter` field; the schema is unchanged. CLI selection requires
`--adapter copilot --copilot-bin /absolute/path/to/copilot`. Authentication is a fine-grained personal access token with
only the "Copilot Requests" permission in `COPILOT_GITHUB_TOKEN` (or `GH_TOKEN`), which must be named in `environment_refs`
(ADR-0056 D2; when set, also in `--redact-env`, ADR-0058) or `secret_env` (ADR-0101); no ambient environment is forwarded, and `COPILOT_ALLOW_ALL` may not be named. The shell tool, the built-in
GitHub MCP server and every other tool outside the file-tool allowlist are denied in v1. A workspace holding `.github/agents`,
`.claude/agents`, `.github/hooks`, `.copilot`, `.mcp.json`, `.vscode/mcp.json`, `.github/mcp.json`,
`.github/copilot/settings.json`, `.github/copilot/settings.local.json`, `.claude/settings.json` or
`.claude/settings.local.json`, or a parent directory holding one of these (except `.copilot`, `.claude/settings.json` and
`.claude/settings.local.json` in the real user home, owner decision A),
fails with `copilot_workspace_config`; instruction files are untrusted context. The final assistant message must be exactly
one JSON object `{summary, artifacts}`. Changed files come from Git with `observed` provenance. The protocol is an unconfirmed
assumption until the spike (`validation/F1.2f-copilot-cli-spike.md`) and smoke (`validation/F1.2f-copilot-cli-smoke.md`)
run; both are NOT RUN. See [examples/copilot-cli-agent.yaml](examples/copilot-cli-agent.yaml) and ADR-0056.

```yaml
    config:
      adapter: copilot
      workspace: /absolute/path/to/repository
      environment_refs: ["COPILOT_GITHUB_TOKEN"]
```

### Installed OpenCode execution (F1.2g)

`adapter: opencode` is an existing `adapter` value; the schema is unchanged. CLI selection requires
`--adapter opencode --opencode-bin /absolute/path/to/opencode --opencode-model PROVIDER/MODEL`
(ADR-0058 refuses a set `environment_refs` variable `--redact-env` does not name): one model per run, from the
command line (ADR-0057 D2); the graph has no model field. Authentication is the provider key (for example
`ANTHROPIC_API_KEY`) named in `environment_refs` (D4) or `secret_env` (ADR-0101); no ambient environment is forwarded, and `HOME`, `OPENCODE_*` and
`XDG_*` may not be named. Shell, web fetch, subagents, MCP and plugins are off in v1: the adapter writes a private
`OPENCODE_CONFIG` that allows only edits. A workspace holding `opencode.json`, `opencode.jsonc`, `.opencode` or `.env`, or
a parent directory holding `opencode.json`, `opencode.jsonc` or `.opencode`, fails with `opencode_config`. The last step's
text must be exactly one JSON object `{summary, artifacts}`. Changed files come from Git with `observed` provenance. The
protocol is an unconfirmed assumption until the spike (`validation/F1.2g-opencode-spike.md`) and smoke
(`validation/F1.2g-opencode-smoke.md`) run; both are NOT RUN. See [examples/opencode-agent.yaml](examples/opencode-agent.yaml)
and ADR-0057.

```yaml
    config:
      adapter: opencode
      workspace: /absolute/path/to/repository
      environment_refs: ["ANTHROPIC_API_KEY"]
```

### Limits (F3.4, ADR-0028)

Two optional integer fields bound wall-clock time. Both are whole seconds from 1
through 86400 and both are absent by default: a graph without them has no limit
and keeps its semantic version byte for byte.

```yaml
limits:
  run_timeout_seconds: 3600   # the whole run, from run_started
nodes:
  build:
    type: shell
    timeout_seconds: 120      # one attempt of this node, from running
```

`nodes.<id>.timeout_seconds` bounds one attempt of a Shell, Agent or Gate node
(for a loop producer it bounds the producer, not its embedded Gate). It is
rejected on a `human` node. `limits.run_timeout_seconds` bounds the run. Both are
semantic content: they change the semantic version, while name and
`metadata.layout` still do not. An empty `limits: {}` block equals no block.

A non-integer value (`1.5`, `"30"`, `true`, `null`) is a parse error and a value
outside 1..86400, or a timeout on a `human` node, is a validation error. Both
use code `E_TIMEOUT_INVALID` and name the path (`nodes.<id>.timeout_seconds` or
`limits.run_timeout_seconds`).

The runtime enforces both. A node deadline ends only that attempt: the node
fails with `failure_kind: timeout` and `reason: node_timeout`; in a loop it
consumes one attempt and the next attempt gets no feedback. A run deadline ends
the run `cancelled` with `reason: run_timeout` (CLI exit code 124). The
executor is cancelled first so it can terminate its process tree gracefully;
an executor that ignores cancellation is abandoned after a bounded wait and the
node fails with `failure_kind: shutdown`. Emitted facts: `cancel_requested`,
`process_terminated` (when the executor reports how its tree ended) and the
`reason` on `node_finished`, `node_terminated` and `run_finished`.

## Edge definition

An edge maps one declared source output to one declared target input.

```yaml
- from: producer.outputs.report
  to: consumer.inputs.report
```

Validation must reject:

- unknown source node;
- unknown target node;
- unknown output;
- unknown input;
- incompatible types;
- duplicate conflicting bindings;
- cycles in the v0 DAG.

These checks belong to F0.2. F0.1 accepts structurally valid documents even
when their references or graph topology are semantically invalid.

### Selecting a JSON field (schema v1, F2.3b, ADR-0040)

An edge or a graph input binding may carry `select`, an RFC 6901 JSON Pointer
into a `json` source value. Only the selected member crosses the binding.

```yaml
schema_version: 1
edges:
  - from: producer.outputs.report       # declared json
    to: consumer.inputs.count           # declared number
    select: /result/count
```

- `select` requires `schema_version: 1` (`E_BINDING_SELECT_SCHEMA_VERSION`). A
  graph that uses no select stays valid as v0 and keeps its semantic version;
  the editor writes 1 only while a select exists.
- The pointer is empty or `/`-separated reference tokens with `~0` for `~` and
  `~1` for `/`; at most 1024 bytes and 32 tokens (`E_BINDING_SELECT_INVALID`).
  An empty `select` means no select. An array index is `0` or a decimal number
  without a leading zero; `-` never names an element.
- The source must be declared `json` (`E_BINDING_SELECT_SOURCE_TYPE`); the
  target must be `string`, `number`, `boolean` or `json`, never `artifact_ref`
  (`E_BINDING_SELECT_TARGET_TYPE`). The usual equal-type rule does not apply
  to a selecting binding; the selected member's own type is checked at run
  time instead.
- These are static diagnostics located at the edge (`edge_index`) or binding
  (`graph_input_binding_index`) with the path `edges[i].select` or
  `graph_input_bindings[i].select`. As with a type mismatch, a binding refused
  for its types provides nothing, so a required target is also reported unbound.
- At run time the pointer is applied to the accepted source value when the
  consumer's inputs resolve. A missing path (`E_BINDING_SELECT_NOT_FOUND`) or a
  selected member whose JSON type differs from the target's declared type
  (`E_BINDING_SELECT_TYPE_MISMATCH`, naming the observed and expected types)
  fails the consumer with a `binding` failure before it starts. Nothing is
  converted: a JSON string `"42"` is not a number, objects, arrays and `null`
  are `json`. No null or default is substituted.
- The semantic version covers `select`.
- Expressions, filters, JSONPath and jq are not supported; complex
  transformation belongs in a node.

## Graph input binding

Top-level graph inputs should be mapped explicitly to node inputs rather than becoming hidden globals.

Schema v0 represents each mapping with `from: inputs.INPUT_NAME` and
`to: NODE_ID.inputs.INPUT_NAME`. F0.3 resolves these references so node
readiness can be derived from declared inputs and dependencies. In schema v1 a
binding from a `json` graph input may carry `select`, with the rules of edges.

## Binding resolution (F0.3)

The YAML binding shape is unchanged. Each edge transfers exactly one value
from a declared node output to a declared node input. Each graph input binding
transfers one supplied graph input value to a declared node input. Values do
not come from node configuration, environment variables, hidden shared state,
or other undeclared sources. Bindings do not evaluate expressions or transform
values; the only exception is the schema-v1 `select`, which passes one member
of a JSON value unchanged.

`graph.CompileBindings` first runs semantic validation. A definition with
errors yields no binding plan; warnings remain available and do not block the
plan. A plan snapshots the port contracts and parsed references so later
changes to a caller's `Definition` cannot change its behavior. Its direct
node dependencies are the distinct, sorted source node IDs of incoming
edges. Graph input bindings add no node-to-node dependency. An edge to an
optional input still declares a data dependency. There is no ordering-only
edge in schema v0.

At run entry, supplied graph input values should be checked with
`BindingPlan.ValidateGraphInputs`: required inputs must be present, supplied
names must be declared, and each supplied value must match its declared type.
For a particular node, `BindingPlan.ResolveNodeInputs` maps supplied graph
inputs and known node outputs into its declared inputs. The caller must wait
for all direct producer nodes to succeed before treating missing node outputs
as terminal errors; determining when that happens belongs to F0.4. A missing
bound node output is always an error, including when the target input is
optional. An absent optional graph input may leave an optional target input
unset, but a required graph input or required target cannot be left unsatisfied.
A present JSON `null` is a value, not an absent input. Resolution errors produce
structured diagnostics and no usable partial input map.

Values have the five declared types. Strings and booleans remain scalars;
numbers use `json.Number` to preserve decimal text; `json` values contain
validated JSON bytes, including objects and arrays. JSON bytes are copied at
the API boundary. Artifact references are nonempty opaque handles passed
through without reading artifact contents or validating artifact existence.
Declared port types and supplied runtime value types must match exactly;
there is no implicit coercion, including between JSON and scalar types. A
selected member keeps its JSON type (string, number, boolean, or `json` for an
object, array or `null`), and that type must equal the target's.

## Graph outputs

A graph output references a node output.

```yaml
outputs:
  report:
    from: final.outputs.report
```

A graph output must reference an output that can be produced on every successful terminal path supported by v0.

## Metadata

Metadata may include non-semantic fields such as description, tags, and future canvas layout.

Visual layout is excluded from the F0.6 semantic graph fingerprint.

### Canvas layout (`metadata.layout`, ADR-0022)

The desktop editor stores node positions inline:

```yaml
metadata:
  layout:
    nodes:
      plan: {x: 120, y: 80}
      backend: {x: 420, y: 40}
```

`x` and `y` are integers in canvas pixels, within -100000..100000. The engine does not validate
`metadata`: a malformed layout, an entry for an unknown node or a non-integer coordinate is ignored by
the editor for that node and survives a save unchanged. A node without an entry is drawn at a
deterministic automatic position. Layout never changes the semantic version or any run identity.
Metadata is therefore an open mapping and is kept separate from execution
fields in the typed definition.

F0.6 hashes a normalized schema-v0 definition with `name` and `metadata`
removed. Edge and graph-input-binding order is normalized; sequence-valued
node configuration such as `args` keeps its authored order. The resulting
version uses a `sha256-v0:` prefix so a future algorithm can be distinguished.

## Parsing and serialization

- A graph definition is exactly one YAML document.
- Anchors, aliases and merge keys are read, within limits: no value contains
  itself, values nest at most 200 deep (counted through aliases), and aliases add
  at most 100,000 values (plus one per input byte) and about 8 MB of text. A
  document over a limit is a parse error that names the line (ADR-0001 amendments).
- Equal keys of one mapping are errors. A file with more than 100 pairs of them,
  counted at every use of a mapping through an alias, is refused with one error on
  the line of the first repeated key.
- `%TAG` directives are refused; tags are written in full.
- `schema_version` is required, must be a YAML integer, and schemas 0 and 1
  are supported. Any other version is rejected with the unsupported-version
  error, which is also how an older build rejects a v1 graph.
- Unknown fields fail at the graph, graph input, node, port, edge, graph input
  binding, and graph output levels.
- Arbitrary keys are allowed only inside the explicit `metadata` and `config`
  extension mappings.
- Malformed YAML, an unsupported version, an unknown typed field, or multiple
  YAML documents returns an error and no partial definition.
- Serialization accepts only schema v0 and v1 definitions; `select` is written
  only when present.
- YAML formatting may be normalized during serialization.
- JSON is an equivalent representation (owner decision D15). A `.json` graph is
  read by the same YAML parser, because YAML is a superset of JSON, and gets the
  same strictness. A JSON graph and the equivalent YAML graph produce the same
  `Definition` and the same `graph_version` (a contract test pins this).
  Serialization still writes YAML.

## Secrets

Raw secrets are forbidden in graph files. Because node `config` is
intentionally opaque, the parser cannot reliably identify whether an ordinary
configuration string contains sensitive data; authors and later node
implementations must not place raw secrets there.

A graph may declare named secrets by reference only (F3.8, ADR-0029). The
optional top-level `secrets` mapping is additive and needs no `schema_version`
bump; it is semantic content, and a graph without it keeps its normalized bytes
and semantic version exactly:

```yaml
secrets:
  gh_token:
    secret_ref: env/GITHUB_TOKEN
```

- A name matches `[a-z][a-z0-9_]{0,63}`. An entry has exactly one field,
  `secret_ref`; any other field, a scalar entry or a missing `secret_ref` is a
  blocking error that names the secret and never repeats its content
  (`E_SECRET_ENTRY_INVALID`, `E_SECRET_REF_REQUIRED`, `E_SECRET_NAME_INVALID`).
- `secret_ref` is `<provider>/<name>`: provider `[a-z][a-z0-9-]{0,31}`, name 1-128
  printable ASCII characters without `/` or whitespace (`E_SECRET_REF_INVALID`).
  `env` is the only provider; `local` is reserved for the OS keychain and
  reported as not available (`E_SECRET_PROVIDER_UNAVAILABLE`); any other
  provider is `E_SECRET_PROVIDER_UNKNOWN`; the diagnostic never repeats the
  provider text, because the field before `/` may be a pasted secret.
- A node assigns secrets with `config.secret_env`, a mapping from a child
  environment variable to a declared secret name. Errors name the node:
  `E_SECRET_ENV_UNDECLARED`, `E_SECRET_ENV_INVALID`, `E_SECRET_ENV_NAME_INVALID`
  (empty, `=`, NUL or `TARMIND_ATTEMPT`), `E_SECRET_ENV_DUPLICATE`
  (case-insensitive), `E_SECRET_ENV_COLLISION` (the variable is also named by the
  node's `env`, `env_allowlist`, `input_env` or `environment_refs`, compared
  case-insensitively) and `E_SECRET_ENV_NODE_TYPE` (Gate, Human or a loop's embedded
  Gate).
- Shell and Agent nodes may have `secret_env` (ADR-0101). An Agent node's secret
  can only be the login key of its own program, under a variable its adapter
  accepts: `claude` accepts `ANTHROPIC_API_KEY` or `CLAUDE_CODE_OAUTH_TOKEN`,
  `cursor-agent` `CURSOR_API_KEY`, `gemini` `GEMINI_API_KEY`, `grok`
  `XAI_API_KEY`, `copilot` `COPILOT_GITHUB_TOKEN` or `GH_TOKEN`, `opencode` only the
  key variable of the provider of `--opencode-model` (ADR-0101 decision 1; none
  without a model), and `codex` none. Which variables are accepted is not part of
  graph validation: the run refuses any other before a secret is read
  (`secret_delivery_unsupported`). In a loop with tiers each variable must be
  accepted by at least one tier's adapter, and an attempt gets only those of its
  own adapter. The value reaches only the environment of that node's CLI
  process.
- Before the loop's Gate, acceptance or any consumer reads them, the outputs of
  an attempt of such an Agent node are searched for the values of all secrets
  assigned to the node, in the forms that redaction knows and in the decoded
  strings and keys of JSON outputs. A hit fails the node with
  `agent_output_holds_secret`, without a retry; the failure names the output,
  the secret and the variable. A value that was split, hashed, transformed in
  another way, or encoded and then wrapped over lines is not recognized, and a
  value shorter than 8 bytes is searched only as it is. Files are not outputs,
  also a file that an output names: the workspace scan looks for the raw value
  there, and only enforce mode stops the run. Use `--policy-mode enforce` where
  an agent with a key feeds another agent.
- The editor does not change secrets: edit operations that would write or drop a
  `secret_env` binding are refused with `secrets_read_only` (ADR-0021 annotation).
  Declarations and bindings are edited as YAML text.
- `E_SECRET_AMBIENT_BYPASS` fails in every mode: a node that is not assigned an
  `env`-provider secret must not name its backing variable in `env_allowlist`,
  `environment_refs`, an `env` key or an `input_env` target.
- `E_SECRET_FLOWS_TO_AGENT` rejects any Agent node reachable over data edges
  from a node with a non-empty `secret_env` that is not an Agent node, directly
  or through other nodes of any type (shell, gate, human and agent nodes do not
  stop the propagation).
  Accepted output is immutable and flows raw to dependents, so a granted child
  that echoes its secret could place the value in an Agent prompt sent to a
  remote model. One error is reported per (source, Agent) pair on the shortest
  path. A direct edge names the source, the target and the edge (`edges[N]`); a
  longer path names the node ids along it (`a -> b -> agent`) and the first edge.
  Variable names and values are never echoed; an empty `secret_env: {}` does not
  trigger it. An Agent node that holds a secret is not a source: its outputs
  are checked (above). Not covered, because they are not edges: a shared workspace file
  written by a Shell or Agent node and read by an Agent (the workspace scan
  applies to it as said above) and the approval context of a human node. Graph input
  bindings, graph outputs, Gate bindings and loop feedback do not carry one
  node's output into another node's Agent input.
- The Shell and Agent executors accept `secret_env` and publish its field descriptor
  (`shell.config.secret_env`, `agent.config.secret_env`) to the editor, so a valid graph passes
  `graph validate`. At run time the runner resolves each assigned secret once,
  before `run_started` (a resume resolves it again), and adds it to the environment of the process of the node
  that is assigned it and no other node, never to a loop's embedded Gate. Resolution
  failures stop the run before any event as preflight errors that name the
  secret and the node, never the variable behind the reference or a value:
  `secret_unresolved`, `secret_empty`, `secret_provider_unavailable`,
  `secret_invalid_value`, `secret_redaction_bound_exceeded`,
  `secret_delivery_unsupported`, `secret_value_in_graph` and `secret_value_in_input`. Every resolved value, with its hex,
  percent-encoded and Base64 forms, is redacted in events, results and CLI/API
  output. Redaction is best effort: a child that transforms its own secret
  is not covered, and a granted process can read, store or send the value. After a
  granted node ends, a scan of its changed files records a `secret_in_workspace`
  Check Result; it detects after the fact and does not prevent. In audit mode it changes no outcome; in enforce
  mode a finding blocks the node (`policy_blocked`). A graph or `--input` that contains the resolved value of an
  assigned secret fails preflight (`secret_value_in_graph`, `secret_value_in_input`)
  before the graph is stored; a secret that is declared but assigned to no node
  is not resolved and so is not checked. How to give an agent its key, and what is and is not protected:
  [CLI, "Give an agent its key"](cli.md#give-an-agent-its-key).

## Execution policy (F3.9a T1, ADR-0029)

**A policy is not a sandbox: only the permissions named below are enforced.** Since F3.9a T4
every run evaluates a declared policy before `run_started`: it decides each
permission's enforcement state on this machine, admits or denies secret grants,
prints the permissions report (`tarmind run`) and records one
`policy_evaluated` per Shell and Agent node run. The runner's mode is
`run --policy-mode audit|enforce`, or `serve --policy-mode audit|enforce` for every
run a sidecar starts; the effective mode is the stronger of the runner's and
the graph's. In `audit` nothing is blocked. In `enforce` a requested permission
this build cannot prevent, contain or delegate fails preflight with
`policy_unenforceable` (exit 3, no events; under `serve`, `POST /runs`
refuses the run with 422 and writes no store entry). Enforced today: Shell
`shell` and `commands` (the launcher, F3.9a T6a), Shell `paths.write` on Linux
with Landlock (`prevented`, F3.9b T8, below), Shell `network: off` on Linux where an
ordinary user can create namespaces (`prevented`, F3.9b T9, below) and Agent `paths.write` under
`isolation: worktree` (`contained`, F3.9a T7). On Windows only Shell `shell` and `commands` are
enforced; a Shell `paths.write` or `network: off` is refused there, and audit mode records both as
`unobserved` ([security model](security-model.md)). Refused: Shell `paths.write` that the kernel cannot hold exactly, Agent `paths.write` without
`isolation: worktree`, and Agent `network`, `shell` and `commands`. A node holding a secret in
enforce must declare `network` (`policy_secret_network_undeclared`) and work
where Git can show what it changed: a `cwd` at the root of a Git work tree with
a commit, no submodules and no unresolved merge, or `isolation: worktree` (only a
loop node in a clean repository without submodules), on Linux or macOS
(`policy_unenforceable` otherwise, ADR-0086). A node
that fails policy preflight has its grants denied (`secret_policy_denied`);
nothing is resolved for a denied grant. A `paths.write` pattern whose directory
leaves the node's root through a symbolic link fails preflight in enforce mode
(`policy_root_escapes`); in audit mode it is a warning in the report and the
permission is recorded `unenforceable`.

**`paths.write` of a Shell node (F3.9b T8, ADR-0094).** In enforce mode the
command and everything it starts can write only below the directories the
patterns name (`src/**`, or `./` for the whole `cwd`), to a private temporary directory in `TMPDIR`
that is removed when the node ends, and to `/dev/null`, `/dev/zero` and
`/dev/full`. A missing directory is created first. A write elsewhere fails with a
permission error, like any other failure of the command. This needs Linux 6.2 or
newer with Landlock. A pattern that names one file, names a directory where a file
is, or goes through a symbolic link, `isolation: worktree` on the
Shell node are refused with
`policy_unenforceable`. The `test_command` Gate of a loop is held to the same directories, with the patterns still
anchored at the node's `cwd` (F3.9f); it gets its own temporary directory, with `GOCACHE` in it unless the check gives
one. Reading, the network and file mode, owner, times
and extended attributes are not limited, nor flags set as `chattr` does. The
command can signal the user's other processes, the runner included, and can ask a
service to write for it (tmux, Docker, the user's systemd). A bind mount or hard link
inside an allowed directory leads outside. `./` at a repository root includes
`.git`, so the command can write hooks that a later `git` command runs. The
command has no terminal: `/dev/tty` cannot be opened. ADR-0094 lists the limits in
full. `sudo` and other setuid programs gain no
privileges, and shared memory in `/dev/shm` cannot be written. A tool with
a cache in the home directory needs it moved, for example `GOCACHE` in `env`.
In audit mode nothing is confined.

**`network: off` of a Shell node (F3.9b T9, ADR-0096).** In enforce mode the
command and everything it starts have no network interface: IP sockets, loopback
included, and abstract Unix sockets reach nothing, and a connection fails like any
other error of the command. Unix sockets with a file path, and sockets outside
network namespaces (vsock), are not limited. The user and group IDs are unchanged,
so files the step creates keep their owner. It runs without capabilities, so
`sudo` and other setuid programs gain nothing, and it has no terminal. This needs
Linux that lets an ordinary user create user and network namespaces; where it
does not, as under some restrictions of distributions, the step is refused. The `test_command` Gate of a loop runs
without the network too, with a localhost of its own where the system allows one; where it does not, the run starts
and says `localhost: unavailable` (F3.9f). A check that cannot be held at its start blocks the node
(`policy_blocked`). `network: on` and audit mode take nothing away.

**`paths.write` of an isolated Agent (F3.9a T7).** The patterns are
`config.policy.paths.write` (with `policy.defaults`), not `allowed_paths`; the
two may differ. The Agent can still write anywhere in its worktree. After each
attempt, after every Gate verdict (red included) and after a red baseline check,
the runtime lists what integration would deliver compared with the run's base
commit: it stages as the snapshot does, but into a private copy of the index and
a private object directory, so the worktree and the repository are not written.
Changed, committed and deleted files and both names of a rename count. **Files
the Gate writes count too** (reports, caches, coverage): Git must ignore them or
`paths.write` must cover them. A path
outside the patterns ends the node at once as `policy_blocked` (a `blocked`
`policy_violation` with reason `out_of_scope_write`, a red `execution_policy`
check, no retry, nothing integrated). The block is what the node reports even
when the attempt also failed or timed out: a timed-out attempt that left such a
file is blocked and not retried. The integration step repeats the check,
also against what the merge would change on the integration tip, because a merge
follows renames that other units made; a refusal there withdraws the node's
accepted outputs, while its `attempt_finished` and `return_envelope` events,
recorded before it, stay in the trace. When only the merged tree is outside the
patterns, the failure says that merging with another unit's rename would place
the change there. The unit's ref (`refs/tarmind/<run>/units/...`) then keeps
the refused content and is listed as not integrated. In `audit` mode an out-of-scope Agent
write is one `recorded` violation over the node's scan window, in a shared
workspace (a Git work tree root) or a worktree, and changes nothing.

Limits: the worktree is no sandbox, and a write to an absolute path outside it
is not seen. The check is per worktree: what one Agent writes into another node's
worktree is judged by that node's `paths.write`. Files ignored by Git are not
integrated, so `enforce` does not check them; the `audit` window includes them. The approval
level (F3.9d) reads a recorded `out_of_scope_write` of every node run it covers.
A `policy` holding only `human_gate_at` (below) is not an execution
policy: it draws no report and no event.

A graph may declare an optional top-level `policy` and a Shell or Agent node an
optional `config.policy`. Both are additive: no `schema_version` bump, and a graph
without `policy` keeps its normalized bytes and semantic version exactly. An empty
`policy: {}` (or a null `policy:`) is the same graph as none.

```yaml
policy:
  mode: audit            # audit | enforce, default audit
  defaults:
    network: off
nodes:
  build:
    type: shell
    config:
      command: go
      args: [build, ./...]
      policy:
        paths: {write: ["bin/**"]}
        commands: [go]
        shell: on
```

- Top-level keys: `mode` (`audit` or `enforce`, default `audit`), `defaults`, a
  permissions mapping every node inherits, and `human_gate_at` (F3.9d, below).
- Permission keys, all optional, in `defaults` and in `config.policy`:
  `paths.write` (a list of workspace-relative patterns in the F1.8 grammar, through
  `internal/domain/scope`; an empty list means no writes), `network` (`on` or `off`),
  `shell` (`on` or `off`) and `commands` (a list of bare command names or clean
  absolute paths; an empty list allows none). An absent key requests no
  restriction. `on` and `off` are strings: `true` and `false` are refused.
- A node key replaces the default for that node; a key the node leaves out keeps
  the default. A node may only be stricter: a subset of the default patterns
  (by pattern coverage), `off` where the default is `off`, a subset of the default
  commands (exact names). A wider value is `E_POLICY_WIDENS_DEFAULT`, naming the
  node and the key. Without a default any value is accepted.
- The effective mode of a run is the stronger of the runner's mode and the
  graph's (`graph.EffectiveMode`): a graph can raise the mode, never lower it. The
  runner flag that sets it is `--policy-mode` on `run` and `serve` (T4).
- Errors name the node and the key and never quote an invalid pattern, command
  or value: `E_POLICY_INVALID` (a block that is not a mapping),
  `E_POLICY_KEY_UNKNOWN`, `E_POLICY_VALUE_INVALID` (wrong type or not in the
  enum), `E_POLICY_PATTERN_INVALID` (absolute, `..`, drive, UNC, stream, NUL or
  outside the F1.8 grammar), `E_POLICY_COMMAND_INVALID` (a relative path with a
  separator, `..`, UNC or a drive-relative form), `E_POLICY_WIDENS_DEFAULT` and
  `E_POLICY_NODE_TYPE` (`config.policy` on a Gate, a Human node, a loop's embedded
  Gate or an unknown type). A top-level `policy` that is not a mapping is a parse
  error that describes the shape only. A policy cannot grant secrets: a
  `secrets` key is unknown.
- A node's `shell` and `commands` also govern the command of its loop's
  `test_command` Gate (refused and `policy_blocked` in enforce, recorded in audit). In enforce mode a Shell node's
  `paths.write` and `network: off` hold that Gate as well (F3.9f).
  The Gate runs in the workspace the node wrote; see
  [F1.4b](features/F1.4b-test-command-loop-check.md) for what that means for the
  meaning of a green check.
- `human_gate_at: L2|L3` (F3.9d T2, ADR-0078 decision 4) is a static check that
  validation applies in full; nothing is evaluated or blocked at run time. Each node
  gets a static level from the graph file (`blastradius.StaticLevel`): a Shell or
  Agent node with a non-empty `secret_env`, an Agent with non-empty
  `environment_refs`, or an Agent or Shell node with `network: on` (its
  `config.policy`, otherwise `policy.defaults`) is L3; any other Agent or Shell
  node, and a `test_command` Gate, is L2; Human nodes and
  the other Gate kinds are L1; an unknown node type counts as L3. Every node at or
  above the threshold must have a Human node among its transitive dependents. A
  graph output whose source node is that node or one of its transitive dependents
  is allowed only when the source waits for an approval that covers it: the source
  is, or transitively depends on, a Human node that transitively depends on the
  node (rule B, owner decision 2026-12-20). An output fed by the node without
  waiting for the Human node is refused even though the Human node exists (for
  example with `on_reject: continue`). Otherwise validation reports
  `E_POLICY_HUMAN_GATE_MISSING` at `nodes.<id>`, naming the node, its level, the
  key and, for an output, the output and its source node; the hint is to make the
  source depend on the Human node's `decision`, and for a Shell node that is at the
  threshold only because of `network: on` it also names `network: off`. Graph input bindings are not
  edges and never count. A Human node before a step does not cover it: in
  `approve -> deploy`, `deploy` needs a Human node that depends on its result.
  Because a node at the threshold cannot wait for a Human node downstream of
  itself, a graph output at threshold L2 comes from a Human
  node or a read-only Gate (L1) that waits for the approval. Any other value (including `L1`, under which every Human node
  would need another one downstream) is `E_POLICY_VALUE_INVALID` at
  `policy.human_gate_at`. The check walks the edges, so `ValidateDataflow` runs it
  too. A v0 Human gate approves a producer's result before downstream use; it does
  not prevent the producer's own side effects (pre-execution approval is F5.9).
- The Shell and Agent executors accept `config.policy` and read it with the same
  graph-owned reader, and the editor receives its descriptors
  (`node.config.policy`, a keyed group shown as YAML under Advanced).

## Validation categories

### Blocking errors

Examples:

- invalid schema;
- duplicate IDs;
- missing node, missing `type` field (`E_NODE_TYPE_REQUIRED`) or a `type` that is
  not `agent`, `gate`, `human` or `shell` (`E_NODE_TYPE_UNKNOWN`, at
  `nodes.<id>.type`; `graph validate` and `run` both reject it with exit 3,
  before any run starts);
- missing referenced node/input/output;
- incompatible binding;
- cycle;
- required input with no source.

An unknown node type is reported with the node ID, the path
`nodes.<id>.type` and a suggestion listing the allowed types (`shell`,
`agent`, `gate`, `human`). `graph validate` exits 3 for it, the same as any
other graph error, rather than failing later at run time.

### Warnings

F0.2 reports a warning for a declared node output that is not consumed by a
valid, type-compatible edge or exposed as a graph output. Invalid edges do not
count as consumers. This warning does not block execution.

`W_EDGE_INPUT_UNUSED` (F0.2 and F2.3, #180) reports an edge whose target node
never reads the input the edge delivers, for example a Shell input with no
`config.input_env` entry. Its location is the edge (`edge_index`, path
`edges[<n>].to`). A node reads an input when a configuration field of its type
names it, as the type's field descriptors declare (`internal/fields`): Shell
`input_env` keys, Gate `input`, `left_input` and `right_input`, human
`context_inputs`, and an Agent's `task` input. A loop reads an input it
forwards (`from: node.inputs.<id>`) only when its embedded Gate's configuration
reads the Gate input the binding lands on; a forwarded input the Gate ignores
is not read. An approval dependency (ADR-0017, ADR-0043) always counts
as read, because schema v0 has no ordering-only edge: an edge into a human node
makes the approval wait for its source, and an edge from a human node's
`decision` output makes its target wait for the approval. The suggestion names
only configuration keys that accept the input's type, and it says that removing
the edge also removes the dependency on its source. Edges named by a
blocking diagnostic, edges to an undeclared input or to a node of unknown type,
and graph input bindings are not checked. The check runs in the validation
paths of `graph validate`, the API and the editor (ADR-0021) and before `run`
and `serve` start a run, not in `graph.Validate`, because the field descriptors
belong to the executors. This warning does not block execution. This rule is a
gap-closing choice for the roadmap's "unused edge" warnings (owner decision
Q17).

A human node with `on_reject: continue` may expose its `decision` only as
graph outputs, and must expose it as at least one. Any edge from that
`decision` to a node input is `E_HUMAN_REJECT_UNROUTED` (ADR-0043): every
bound node would run after a rejection, and no node kind can judge the verdict
string (a `command` Gate compares files, not values). A Gate node of kind `test_command` outside a loop is
`E_GATE_KIND_LOOP_ONLY` (ADR-0042).

Unreachable-node analysis and parallelism suggestions are later work.

Warnings should not block execution unless promoted by policy.

## Round-trip requirement

Parsing and serializing a valid graph may normalize formatting but must preserve semantic meaning.

Schema v0 uses the complete decoded `Definition` as its normalized round-trip
representation. Tests compare typed structures, not byte-for-byte YAML or map
iteration order. A semantic hash is outside F0.1.

## Gate node (F1.4)

Each `type: gate` has one nonempty `check_id` (at most 256 UTF-8 bytes) and
`kind`. Unknown or irrelevant config fields are rejected in stable key order
with the node ID. Referenced ports must be declared required with the types
below. Only `verdict: {type: string}` may be declared as an output.

| Kind | Config and bound inputs |
| --- | --- |
| `command` | `command: /usr/bin/diff`, canonical absolute `cwd`, `left_input` and `right_input` name required string ports containing relative file paths |
| `json_predicate` | `input` names a required JSON object port; `field` is a nonempty list of literal object keys, `operator: eq` or `ne`, exactly one of `expected` scalar/null or `expected_json` containing a JSON scalar/null literal string |
| `test_command` | Loop-embedded Gate only (F1.4b, ADR-0042): `command`, optional `args`, canonical absolute `cwd`, optional `env_allowlist`/`env`, required `side_effects` (`none` or `workspace_writes`, a declaration that is recorded but not enforced) and `input` naming a required string or JSON port, optional `confinement` (`none`, the default, or `required`). Exit 0 is green, any other exit red with bounded evidence; exit 126 or 127 after an attempt ends the node as `check_broken` with no further attempt or tier; not read-only |
| `reported_file_scope` | `input` names a required JSON array port of `{path, provenance?}` records, `allowed_paths` is an explicit list of exact file paths or directory prefixes ending in `/` |

`confinement: required` (F3.9f, ADR-0068) runs the command held to fixed limits, on every run of the check: the
baseline, the golden proof, every attempt and a resumed run. On Linux it has no network but, where the machine allows
it, a localhost of its own (where it does not, preflight warns with `W_CONFINEMENT_LOCALHOST`); it writes only below its `cwd` (the same place of its worktree) and a private temporary
directory that `TMPDIR` names and that also holds `GOCACHE` unless the check gives one; and it cannot read the files
of a fixed list of credential locations below `HOME`. Where the limits cannot be applied, preflight fails with
`E_CONFINEMENT_UNAVAILABLE` and nothing starts; a start that cannot be confined fails the node with
`E_CONFINEMENT_FAILED` (`policy_blocked` where an enforced policy holds the check too), without a verdict or a further
attempt. The Check Result reason ends with the limits in force.

A default Ubuntu 24.04 refuses `confinement: required` in preflight: its AppArmor policy restricts user namespaces
(`kernel.apparmor_restrict_unprivileged_userns = 1`), and the check's command could not be executed under the limits
(`exec: permission denied`, measured on a GitHub runner, 2026-12-31). The [security model](security-model.md) says more.

It is not a sandbox; the [feature spec](features/F3.9f-check-confinement.md) lists what it does not protect. The key
enters the semantic hash only when present.

Numeric equality is mathematical without float rounding (1 equals 1.0,
numbers differ from strings). For decimal/exponent values or integers beyond
the native YAML integer range, use `expected_json: '1.00000000000000000001'`.
Floating-point `expected` shorthand is rejected because opaque YAML decoding
may already lose precision. Generic config parsing and graph hashing do not
change. Missing predicate fields give red even for `ne`; malformed/traversed
non-object or non-scalar values are errors.

Paths reject absolute/drive paths, NUL, backslashes and any parent traversal
segment. Dot/repeated separators normalize; directory prefixes match segment
boundaries. Scope evidence is always `source: reported`, sorted/deduplicated,
and bounded with an omitted count; it does not assert Git verification.

Command checks support Darwin/Linux trusted `/usr/bin/diff`; `command: /usr/bin/diff` is the only accepted value on every platform and on Windows it names the semantics, where the Gate compares the two opened files in process (exit 0 match, 1 differ, no diff text). No args,
options, alternate binary, scripts, shell or caller environment may be supplied.
Both files must be regular and confined under a symlink-free explicit cwd.
On Darwin/Linux the implementation preopens them read-only and supplies only `/dev/fd/3` and
`/dev/fd/4` operands, `LC_ALL=C`, context termination and a one-second pipe-drain
limit. Exit 0 is green, 1 red; other exits/start/cancellation are errors.
This is a restricted read-only operation trusting OS binary integrity, not a
sandbox against hostile concurrent filesystem changes.

Green publishes only the declared `verdict: green` and runs dependents once;
red fails and blocks dependents with no accepted outputs. Both emit schema-5
`gate_check` before `node_finished`, with version-1 check result identity,
kind/verdict/reason, typed evidence, required nonnegative `duration_ns` and
`scope.checked_inputs` containing actual checked port names. Each stream
retains at most 8192 bytes after streaming redaction,
with omitted safe-byte counts; byte evidence serializes as base64. Facts have
at most 32 evidence items and 32768 encoded payload bytes, are validated and
copied before retention, and remain available after progress/live omissions.
Readers accept every earlier event schema; schema-4 Gate facts decode as distinct legacy
minimal payloads without invented duration/scope. Full results require schema 5;
CLI envelope remains version 1. Optional evidence references distinguish known
identifiers, unavailable or invalid diagnostic references, and absence. File
references may include positive lines; test/diff/artifact identifiers are opaque.
No reference lookup or correction permission is inferred from these fields.
See ADR-0012, ADR-0013 and `docs/examples/gate.yaml`.

### Node-local correction loop (F1.6)

An Agent (and, since F1.6a/ADR-0018, a Shell node) may declare `loop` alongside `config`. The embedded Gate is not a
DAG node and exports no outputs. `max_attempts` is an integer from 1 through
10, including the initial produce call; omission defaults to 3. Explicit null,
zero, fractions and out-of-range values are invalid. The Agent must explicitly
author `config.allowed_paths`; an empty list means no intended changes. This
scope remains advisory, without filesystem enforcement or rollback.

```yaml
loop:
  max_attempts: 3
  gate:
    inputs:
      candidate: {type: json, required: true}
    config:
      check_id: candidate-quality
      kind: json_predicate
      input: candidate
      field: [ok]
      operator: eq
      expected: true
  bindings:
    - from: candidate.outputs.raw_metadata
      to: gate.inputs.candidate
```

Bindings select declared `candidate.outputs.PORT` or `node.inputs.PORT` and
supply declared `gate.inputs.PORT` of exactly the same type. Targets are unique,
required Gate inputs must be bound, and at least one binding must consume a
candidate output. External values first enter the producer's ordinary inputs
through ordinary graph bindings. Gate `type`, `outputs`, and nested `loop` fields
are invalid. Ordinary DAG edges remain acyclic and publish only green candidate
outputs. Accepted peers do not rerun; the existing batch barrier remains.

Composition must implement optional runtime `LoopPreflight` and observed
execution. All loop Agent/Gate static configuration is validated before any
adapter detection; detection must affirm correction-feedback transport. Only
valid red results retry. Invalid candidates, provider/process failures, Gate
operational errors and inconsistent observations stop the node without retry.
Exhaustion uses failed node/run states with `needs_intervention` failure kind,
`E_LOOP_NEEDS_INTERVENTION`, and the existing CLI run-failure exit code 4.
See ADR-0014.

#### Tiers (F1.6b, first slice)

An Agent loop may name several adapters as an ordered ladder, so that a cheap
one tries first and a stronger one only after deterministic red verdicts:

```yaml
config: {workspace: /repo, task: Fix the bug, allowed_paths: [src/]}  # no adapter here
loop:
  max_attempts: 3
  tiers:
    - {adapter: codex, attempts: 2}
    - {adapter: claude, attempts: 1}
  gate: ...
```

- `tiers` is a nonempty list. Each tier has an `adapter` (an adapter ID of this
  build) and explicit `attempts` from 1 through 10. The attempts of all tiers must
  add up to `max_attempts` (3 when omitted), else `E_LOOP_TIERS_BUDGET`.
- The tiers name every adapter of the node, so `config.adapter` next to them is
  `E_LOOP_INVALID`, as are `tiers` on a Shell loop and an empty list. An adapter
  this build does not have is `E_LOOP_TIERS_ADAPTER`. A tier `config` mapping is
  reserved for the `model` adapter (ADR-0066), which is not implemented; until then
  a nonempty one is `E_LOOP_INVALID`.
- All tiers share the node's `config`, **including `environment_refs`: every
  tier's process receives every named variable**. Do not name a key that one of
  the adapters must not see.
- Attempt *n* uses the first tier whose cumulative `attempts` is at least *n*. Two
  consecutive red Check Results on one tier with the same reason and evidence (the
  SHA-256 of the reason and the bounded, redacted evidence) end that tier early; the skipped attempts are neither
  run nor counted. A timed-out attempt uses up its tier's budget, has no evidence
  and therefore breaks a repetition.
- How much a repeated red says depends on the Gate kind:
  - `json_predicate` evidence never changes; only its reason does. `predicate field
    missing` followed by `predicate mismatch` is not a repetition. Two mismatches are,
    even with different values.
  - `command` on Windows has a constant reason and records only the exit code, which is
    always 1 on red. Such a Gate **always** ends a tier after its second consecutive
    red, the last tier included, so the node can need intervention with attempts left. On
    Linux and macOS the evidence holds the bounded `diff` output; it repeats when that
    output does, for example for two binary files.
  - `test_command` compares the exit code and the bounded output. A command that
    prints nothing repeats whenever its exit code does.
  - `reported_file_scope` and `changed_files_scope` compare the out-of-scope paths.
- A `test_command` check that exits 126 or 127 is not corrected and does not
  escalate: the node fails as `check_broken` (exit 4), and no tier follows (ADR-0042,
  amendment 2026-12-30). A test result must use another exit code.
- The latest red Check Result is the next attempt's feedback, across tiers too.
- When the last tier ends, by its budget or by repeated evidence, the node needs
  intervention (`E_LOOP_NEEDS_INTERVENTION`, exit 4).
- Every tier is checked before the first attempt: its configuration, that its
  adapter is registered with the runner (`--adapter`, repeatable) and available
  with correction feedback, and the `--redact-env` rule for `environment_refs`.
- `attempt_started` records the 1-based `tier`, its `adapter` and, on the first
  attempt of a later tier, `escalation_reason`: `tier_exhausted` or
  `identical_evidence` (event schema 22).
- A finished stored run's `summary.json` names in `accepted_tiers` the tier that
  accepted the result of each succeeded tiered node (F1.6b spec, slice 4).

A loop without `tiers` keeps its semantic hash, behavior and events. The order of
the tiers is semantic. The visual editor cannot edit tiers. Its targeted loop
edits keep them and it refuses to replace a whole loop that has them, but removing
the loop (`clear_loop`) removes its tiers too. The Agent then names no adapter until
`config.adapter` is set. See ADR-0066.

#### Baseline (F1.4c)

A loop with a `test_command` Gate may run that Gate once before attempt 1, to
stop before any producer or model call when a correction loop cannot help:

```yaml
nodes:
  fix:
    type: agent
    config: {adapter: codex, workspace: /repo, allowed_paths: [src/]}
    inputs:
      task: {type: string, required: true}
    outputs:
      raw_metadata: {type: json, required: true}
    loop:
      max_attempts: 3
      baseline: {require: red}
      gate:
        inputs:
          task: {type: string, required: true}   # exists before attempt 1
          candidate: {type: json}                # optional: absent in the baseline
        config:
          check_id: tests
          kind: test_command
          command: go
          args: [test, ./...]
          cwd: /repo
          env_allowlist: [PATH, HOME]
          side_effects: none
          input: task
      bindings:
        - {from: node.inputs.task, to: gate.inputs.task}
        - {from: candidate.outputs.raw_metadata, to: gate.inputs.candidate}
```

- `require` is required and `red` is its only value. `baseline` on another Gate
  kind, a null block and an unknown key are errors.
- `test_command` always needs `input`, a required string or JSON Gate input, and a
  loop always needs a candidate binding. So bind `input` from `node.inputs.PORT`
  and bind the candidate to a second Gate input **without** `required`, as above. The
  values only order the check; they never reach the command. A required Gate input
  bound to a candidate output is `E_BASELINE_NEEDS_CANDIDATE`.
- `golden_patch` (optional) is the canonical absolute path of a unified diff that is known to
  be correct. After a red baseline the runner applies it with `git apply` in a temporary worktree of the
  repository at `HEAD` and runs the check there, in the same directory. Attempt 1 starts only when that check is
  green. The source checkout and its index are not changed, uncommitted changes are not part of the proof,
  and the worktree is removed again. It holds only what `HEAD` holds: a check that needs ignored or
  uncommitted files, such as installed dependencies (`node_modules`, a virtual environment) or a new test
  file, does not turn green there. A node with `workspace_view: integrated` is proven in its view instead of at
  `HEAD`, so its patch is written against the files of the view.

  | Golden proof | Result |
  | --- | --- |
  | check exits 0 | attempt 1 starts |
  | check exits otherwise or cannot start | node `failed`, `failure_kind: check_unproven`, exit 4 |
  | the node's policy refuses the check, or cannot hold it at its start | node `failed`, `failure_kind: policy_blocked`, exit 4, no `golden` result |
  | patch file missing, unreadable or not applicable | node `failed`, `failure_kind: golden_broken`, exit 4 |

  It needs Linux or macOS and a Git repository without submodules and filter drivers whose
  `HEAD` contains the `cwd` of the check, and the `cwd` of a step whose `paths.write` is enforced, because
  the patterns start there in the temporary worktree; otherwise the run fails preflight, with
  `E_BASELINE_GOLDEN_NO_GIT` when there is no repository. With an enforced `paths.write`, a patch that
  removes the step's `cwd`, or replaces it by a link, while the check's directory stays blocks the node
  (`policy_blocked`, `paths_write`): the writable directories start there, so the check is not started.
  `command` and `args` are not rewritten: use relative
  paths in them, because an absolute path leads to the source checkout. A relative `command` names a file of
  the temporary worktree, whose path differs in every run, so a `policy.commands` list cannot hold it and in
  `enforce` mode the proof is `policy_blocked`. With such a list, run the script through a listed interpreter:
  `command: /bin/sh`, `args: [./check.sh]`. The proof has no event
  of its own: since event schema 28 `baseline_check` holds its `golden` result, and `node_finished`
  carries the failure kind.
- The baseline is not an attempt and does not use `max_attempts` or a tier. The run
  records one `baseline_check` event (event schema 23) without an attempt ID:

  | Baseline | `classification` | Result |
  | --- | --- | --- |
  | exit other than 0, 126 or 127 | `red` | attempt 1 starts |
  | exit 0 | `baseline_green` | node `failed`, `failure_kind: baseline_green`, exit 4 |
  | exit 126 or 127, or the command cannot start (also a missing `cwd`) | `check_broken` | node `failed`, `failure_kind: check_broken`, exit 4 |

  A timeout of the check, a signal or lost evidence is an operational error (failure
  kind `executor`), never a classification; `node_finished` then carries
  `E_BASELINE_CHECK_TIMEOUT`, `E_BASELINE_CHECK_SIGNAL` or `E_BASELINE_CHECK_ERROR`. A cancellation cancels the node. The
  producer starts in none of these cases.
- With an enforced `paths.write`, a directory that a pattern names and that is missing is created before the
  check starts, the baseline included. A check that only asks whether such a directory exists is therefore
  green before the step, and the node ends `baseline_green`.
- A check that runs a file the change adds must test for that file first and exit
  with 1, for example `test -f new_test.sh || exit 1`; otherwise it exits with 127 and
  is `check_broken`.
- `timeout_seconds` bounds one producer attempt, so it does not bound the baseline.
  The check has the same 10-minute bound as in the loop.
- The baseline is a round of its own in the batch: attempt 1 of the node starts
  after the current round of its batch. When a sibling fails in that round, the node is
  cancelled without an attempt.
- A `workspace_writes` check can leave files before attempt 1. They belong to the state
  before that attempt, so its recorded diff does not show them. With
  `isolation: worktree` the accepted unit is the whole worktree, so such files are
  integrated with it unless Git ignores them. Let the check write to ignored paths or
  outside the worktree to avoid that.

A loop without `baseline` keeps its semantic hash, behavior and events. Like
`tiers`, the visual editor keeps the block and cannot edit it. See ADR-0067.

### Explicit static units (F1.7)

Optional top-level `units: [a, b, c, d]` enrolls an unordered set of existing
loop-enabled Agent or Shell node IDs (Shell since F3.1c, ADR-0041). UnitID equals NodeID. Reject null, empty lists,
non-string/missing/unknown/duplicate/nonloop references and other node types before adapter
detection. Unit IDs are node IDs, so they have at most 128 characters. Membership order never adds execution
ordering and is sorted only for semantic hashing. Absent membership preserves
prior graph bytes/hashes and F1.6 scope behavior. Split opaque multi-item
producers into static nodes to retry them separately; no dynamic fanout exists.
Existing `NODE.outputs.PORT` edges and graph outputs read accepted values only.

Enrolled `allowed_paths` normalize complete portable relative paths and directory
prefixes. `./` means the whole workspace. Reject absolute/drive paths, NUL,
backslashes and any parent-traversal segment. Preserve all normalized entries:
maximum 32, maximum 512 UTF-8 bytes each, maximum 8192 encoded JSON bytes for the
complete scope. Validate these bounds after configured redaction too; never
silently truncate enrolled intent. A Return Envelope's scope_redacted flag makes
sanitized opaque path text distinguishable from literal normalized paths.
Unenrolled Agent input/feedback contracts remain unchanged.

In unit-mode all Agent producer/check cycles, including unenrolled Agents,
serialize unless bounded read-only Git inspection proves distinct canonical
physical workspaces/worktrees with nonnested writable roots. Equal roots,
nested roots, sibling directories within one checkout, symlink aliases and
unknown identities serialize. Distinct linked Git worktrees retain concurrency
despite a shared common Git directory. Advisory disjoint scopes cannot authorize
parallel writers in one checkout. Stable ordering, logical batch barriers and
Shell semantics remain unchanged. No cross-run or external-writer lock exists.

Schema7 `declared_scope_conflicts` reports potential declared overlap, unknown
scope or unknown identity, capped at 64 details plus an omitted count. It is
retained independently of progress limits and makes no assertion of actual
file changes or filesystem isolation. Green `return_envelope` freezes accepted
runtime values/provenance once; red retries only that unit within its existing
budget. Operational failures produce no envelope. Readers retain every earlier schema,
typed CheckResults/attempt lookup support5/6/7, CLI schema stays1. See ADR-0015,
[static-unit example](examples/scoped-retry.yaml) and the
[prepared real-Codex recipe](validation/F1.7-real-codex-demo.md).

### Git-observed changed-files scope (F1.8)

An Agent loop may select embedded Gate `kind: changed_files_scope` with
`check_id`, `input`, `mode: warn|deny`, `workspace`, and explicit `allowed_paths`.
The required `input` is a string or JSON candidate port bound from a declared Agent
output under the existing loop binding contract. Its value is a dependency,
not a source of changed-file evidence. Gate workspace and scope must equal the
Agent's declarations. The Gate does not trust `changed_files` output.

Rules are exact repository-relative files, directory prefixes ending `/`,
terminal `/**` as a directory-prefix alias, and `./` for the whole repository.
No other glob syntax is supported. Dot/repeated separators normalize; absolute
or drive paths, backslashes, NUL and every `..` segment are rejected. Prefixes
match whole directory components (`internal/runtime/**` does not allow
`internal/runtime2/file.go`). Empty scope permits no changes. Enabled scopes
are bounded to 32 entries, 512 bytes each and 8192 encoded bytes.

The runtime captures a Git index/working-tree snapshot immediately before the
first Agent attempt and retains it across correction attempts. It records HEAD
for diagnostics but compares actual snapshots, including unchanged initial
dirt, staged changes, untracked files (including ignored paths) and deletion.
Renames check both old and new paths as removal/addition. Warn violations emit a green
CheckResult with `reason: changed_files_outside_scope` and Git evidence; deny
violations emit red and use existing retry/blocking behavior. Warn Git failures
emit a green `changed_files_scope_indeterminate` diagnostic; deny Git failures
are operational errors with no invented verdict. Schema-8 CheckResults retain
mode, allowed scope, baseline HEAD, observed count and bounded sorted offending
paths. Individual offending paths are retained within the overall CheckResult
payload budget, without a separate 512-byte cutoff. Large ignored trees can
make inspection fail: deny remains operationally blocked and warn records an
indeterminate result. Scope checking detects writes after they occur; it neither
prevents nor rolls them back. External concurrent writers remain indistinguishable before
worktree isolation. See ADR-0016.

### Workspace isolation (F3.1, F3.1c)

An Agent or Shell that is a loop producer and is listed in top-level `units` may set
`config.isolation: worktree`. `none` and an absent value keep the shared-checkout
behavior above, byte for byte, including the semantic hash of every graph that
does not use the key. `isolation` is semantic content, so the semantic version
changes when it is present. Any other value, or `worktree` on a node that is not
a loop Agent or loop Shell enrolled in `units`, fails preflight before `run_started` and names
the node. `graph.workspace` stays the source repository and the only workspace
path in the graph; the runtime derives each node's worktree and points the
Agent and its embedded Gate at it. The graph never contains a worktree path.

At run start the source must be a clean Git checkout (tracked files), resolved
to one base commit that every isolated node of the run starts from. All isolated
nodes of a run must resolve to one source repository. The runtime needs a
workspace manager (the CLI supplies one); without it a graph that asks for
isolation fails preflight. One worktree per node run is created before its first
attempt and persists across correction attempts. Only an accepted attempt is
integrated: its worktree is snapshotted as a commit under
`refs/tarmind/<run>/units/` and three-way merged onto
`refs/tarmind/<run>/integrated`, serially in sorted node-ID order. A merge
conflict never auto-resolves: the run ends `needs_intervention` with the unit's
outputs still recorded, dependents are skipped, and the conflicting unit's
worktree is retained under the default policy. The user's branch, index and
working tree are never written. A worktree is a separate directory, not a
sandbox. Isolated nodes schedule concurrently with each other and with
shared-checkout Agents, and `declared_scope_conflicts` is not reported for them.
Retention (`never|failed|always`, default `failed`) is described in ADR-0024 and
`internal/runtime/AGENTS.md`. Untracked and ignored source files are not present
in a worktree. Isolation is not available for standalone Shell, Gate or Human
nodes, and without `workspace_view` no node sees upstream file changes.

Limitations that remain: isolation is not a sandbox and the agent can still write
to the source by absolute path. When an isolated node exists, the runtime
observes the source checkout before `run_started` and again before
`run_finished` and emits `source_workspace_changed` (sorted, bounded paths, or
`indeterminate: true` if the inspection could not complete); it is a diagnostic
and never fails the run. Agent task text must not ask the agent to stage or
commit, because the worktree index lives outside the sandbox's writable root.

Platforms: Linux and macOS. On Windows only loop Shell units can be isolated (#701), and a Shell without `loop` can read a
view of them; an Agent is refused there, and so is a `golden_patch`. On Windows a junction counts as a symlink in the
rules below, and a unit that leaves files behind a junction anywhere in its worktree fails instead of being integrated.
What else does not work there is listed in the
[F3.1 spec](features/F3.1-workspace-isolation.md#windows).

The embedded Gate's `cwd` (`command`, `test_command`) or `workspace`
(`changed_files_scope`) is moved to the same directory of the node's worktree
(#404, ADR-0024 amendment of 2026-12-22). Symlinks are resolved in the source
first, so a tracked symlink to an absolute path of the source checkout leads to
the worktree's own copy. The Gate's `command` and `args` are never rewritten: an
absolute source path in them reaches the source checkout, not the candidate. To
check a directory the Agent will create, commit a file in it first, or set `cwd`
to a committed parent and enter the new directory from the command by a relative
path (`cd newpkg && go test ./...` run by a shell).
Preflight fails, naming the node and the key, when the
directory is outside the repository, does not exist in the source checkout, or is
not a directory of the base commit; an untracked or ignored directory, or one the
Agent is expected to create, therefore cannot be a Gate directory.

The mapped directories of an isolated Agent or Shell must stay real directories
(#425, ADR-0024 amendment). Before every attempt, before the Gate and before the
snapshot the runtime checks that neither the directory, a parent nor the worktree
root was replaced with a symlink and that the worktree's `.git` file is unchanged.
A replacement fails the node with `E_WORKSPACE_REPLACED`, naming the node and the
key; it is not a red verdict and is not retried. Symlinks elsewhere in the
worktree are allowed, and deleting the directory is an ordinary change. The check
also runs after an attempt that failed by itself and then reports both errors; a
timed-out attempt keeps `failure_kind: timeout`, and its retry is checked before
it starts. The check is not confinement: a symlinked file inside the directory, an
absolute path, a process left running, changed metadata in the source's
`.git/worktrees/<id>` or a mount inside the worktree can still reach files outside
the worktree. A mount does not fail the node, unless it covers the worktree root or its
`.git` file, which is a replacement. Tarmind never removes a worktree with a mount in
it or in its `.git/worktrees/<id>`, because that would delete the files behind the mount:
it is reported as `cleanup_failed`, and the run result names the mount and the steps by
hand (#434). A worktree kept for another reason is not checked and carries no such
warning; look for mounts before you delete it.

A Shell has no `workspace`, so its `cwd` decides (F3.1c, ADR-0041). An absolute
`cwd` selects the Git worktree that contains it; a relative or absent `cwd`
selects the one that contains the runner's working directory, and is then
resolved against that repository's root, unlike a Shell without isolation. The
command runs in the same relative directory of the node's worktree. Symlinks are
resolved first; a directory outside the repository, or one the base commit does
not contain, fails preflight. An embedded Gate `cwd` or `workspace` follows the
same rule. `command` and `args` are never rewritten: an absolute path in them
reaches the source checkout. A Shell unit declares no scope, so its Return
Envelope has an empty `intended_scope`, and `changed_files_scope` stays
unavailable to it. All files left in the worktree by the accepted attempt that
Git does not ignore are integrated, including those of earlier rejected attempts
that it did not remove. Ignored files are not integrated: they are deleted with
the worktree under the default retention.

### Views of upstream units (F3.1b)

`config.workspace_view: integrated` makes a node read the run base plus the accepted, integrated isolated units it
depends on through edges, directly or through other nodes. `source`, or no key, changes nothing, and the key
enters the semantic version only when present. Only these nodes may have it:

| Node | With `integrated` |
| --- | --- |
| Agent with `isolation: worktree` | its worktree starts at the view; only its own changes are its unit |
| Shell without `loop` | runs in a temporary worktree of the view, at the same directory as its `cwd` |
| Gate of kind `command` | the same |

A Shell or Gate with a view needs an absolute `cwd` that is a directory of the source repository at the run base.
What it writes there is discarded; the worktree is removed or kept by `--retain-worktrees`. A view is not a
sandbox. Preflight refuses any other node (a Human node, a Shell with a loop (F3.1c), an Agent without
isolation, a Gate inside a loop or of another kind), any other value, and a node with no upstream unit. An edge is
a data dependency: do not add one only to see files. A run of a graph with views cannot be resumed.

The view is one commit, kept at `refs/tarmind/<run>/views/`. Upstream units that conflict end the run
`needs_intervention`; so does a conflict of an upstream unit with another unit on the integrated ref.
