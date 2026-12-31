# ADR-0102 - Graph chat: an installed agent proposes a graph draft

**Status:** proposed
**Date:** 2026-12-31
**Feature:** F3.13 (`docs/features/F3.13-graph-chat.md`)
**Amends when accepted:** ADR-0060 decision 4.2 (one engine-made workspace that is not in the repository list),
ADR-0021 decision 2 (four routes join the renderer's allowlist), ADR-0036 decision 1 (one feature is added to
Phase 3 that the source roadmap does not list)
**Related:** ADR-0014 (bounded loop), ADR-0019 (loopback API), ADR-0020 (graph edits), ADR-0042 (`test_command`),
ADR-0058 and ADR-0062 (sign-in names), ADR-0066 (tool-less model adapter), ADR-0089 (the person chooses the agent)

## Context

The owner asked for a chat with an agent in Phase 3 that creates graphs and corrects errors in them. The source
roadmap has no such feature. Graph authoring today is the canvas, the inspector, the YAML view and the templates.

Facts that bound the decision:

- A graph can hold Shell commands, permissions and secret references. Text from a model that becomes a graph is
  untrusted input that may later execute.
- `graph.Validate` and the executors' `ValidateNodeConfig` already decide whether a graph is valid, with a code,
  a location and a suggestion per problem (ADR-0021 decision 7). No model is needed to judge that.
- The installed-CLI adapters (F1.2 to F1.2g) take a task, edit files in a Git workspace and return a `summary`.
  They are one-shot: no adapter resumes a CLI session.
- The runtime already has what a chat turn needs: a loop of at most N attempts with typed feedback (ADR-0014), a
  command as a check (ADR-0042), progress events, cancellation, timeouts and a durable trace.
- `serve` runs an Agent node only in a repository the person registered (ADR-0060 decision 4.2).
- The renderer is not trusted with paths or with adapter configuration (ADR-0021, ADR-0060).

## Decision

1. **The agent proposes, the engine checks, the person applies.** A chat turn returns a reply and at most one
   proposed graph text. A turn never writes the person's graph file, never saves and never starts a run of the
   proposed graph. Applying puts the text in the editor's unsaved draft as one undo step. Saving and running stay
   the existing, separate actions of the person.
2. **A turn is an ordinary run.** The engine builds a graph with one loop Agent node and executes it through the
   existing runtime. The check is a `test_command` that starts the engine's own binary on the proposed file. The
   turn therefore has attempts, `gate_check` results, progress, cancellation and a stored log with no new event
   type, no event schema change and no second execution path. At most 3 attempts.
3. **The check is deterministic.** A proposal is accepted when it equals the turn's base text byte for byte (the
   reply is then only an answer), or when it parses, has no diagnostic of severity `error`, and leaves the
   secret declarations and bindings of the base unchanged. The base is kept outside the agent's workspace. An empty
   `adapter` or `workspace` of an Agent node does not fail the check: it is reported as something the person must
   fill, because only the person knows it (ADR-0089).
4. **A private workspace.** The engine creates a temporary directory with its own Git repository for each turn. It
   holds the draft, its diagnostics and an authoring guide generated from the engine's own field descriptors. It is
   removed when the turn ends. This directory is admitted without registration (amending ADR-0060 decision 4.2);
   the exemption belongs to the chat's own composition and cannot be asked for by a graph or a request.
5. **Only installed, configured agents.** A turn uses an adapter registered at sidecar start (ADR-0060). The person
   chooses it. There is no built-in model, account or default provider. Without a configured agent the chat is
   unavailable and the rest of the editor is unchanged.
6. **What leaves the machine is stated before it does.** A turn gives the chosen agent the draft text, its
   diagnostics, the guide, the person's message and earlier messages of the conversation. It gives no repository
   content, no repository path beyond what the draft itself contains, no run data and no secret value. The chat
   says this before the first message, and nothing is sent until the person sends one.
7. **The engine owns the conversation.** Messages, proposals and the active run are held in `serve` memory per
   graph grant, within fixed limits, and die with the process. The renderer reads them back after a reload.
8. **Routes.** `POST /graphs/chat/open`, `/graphs/chat/turns`, `/graphs/chat/stop` and `/graphs/chat/clear`, each
   addressed by grant in the body. They take a message as data for an agent, never a command. Electron main
   allowlists the exact paths and body keys.

## Alternatives considered

### Alternative A: call a provider API directly from the engine or the desktop

Pros:

- Token streaming, native tool calls and real multi-turn sessions.

Cons:

- A second way to reach a model beside the adapters, with its own keys, and a provider dependency in a product
  that orchestrates existing agents. Rejected.

### Alternative B: the tool-less `model` adapter (F1.6b) as the only backend

Pros:

- Cheaper, needs no installed CLI, works with a local model, and cannot read other files.

Cons:

- It is not registered in the product yet (F1.6b is in progress). A turn is defined against the adapter contract,
  so this adapter can be offered once F1.6b wires it. Not a prerequisite.

### Alternative C: the agent emits ADR-0020 edit operations instead of YAML

Pros:

- Edits outside the vocabulary are impossible and untouched text is preserved by construction.

Cons:

- Agents edit files well and would need a tool channel (MCP, denied in every adapter) or a strict JSON reply for
  operations. A file with anchors could not be corrected, and neither could one that does not parse, which is a
  main use of the feature. The proposal is a diff the person reviews, so lost comments are visible. Rejected for
  v1.

### Alternative D: the agent edits the real file in the repository

Pros:

- No proposal step, and the agent sees the project.

Cons:

- It bypasses the grant and the save checks of ADR-0021, competes with the open draft and gives the agent the
  whole repository to write to. Rejected.

### Alternative E: a new chat subsystem with its own events

Pros:

- Chat turns would not appear among runs.

Cons:

- It duplicates the loop, cancellation, limits and trace, and adds an execution path outside the run log, which
  AGENTS.md rule 8 forbids. Rejected.

## Consequences

### Positive

- Creating and correcting graphs reuses the loop, the validator and the trace that the product sells.
- A wrong or hostile proposal is a diff on screen until the person applies, saves and runs it.
- No new dependency, event type or graph field.

### Negative / trade-offs

- Each turn starts a CLI process: seconds of delay and a full agent's cost for a small edit.
- The workspace is not a sandbox. An agent CLI may be able to read files elsewhere that the person can read, as in
  any Agent run (ADR-0051 to ADR-0057, ADR-0010). The guide tells it not to, which is not enforcement.
- Without repository content the agent guesses project commands. It must ask, or the person must say them.
- A valid graph can still be the wrong graph. The check proves form, not intent.
- A turn is a stored run, so by default it appears in Runs and a failed one in the Inbox. Where the UI shows turns is
  open (F3.13-Q2).
- The real CLIs behind six of the seven adapters are not verified end to end, and the chat inherits that.

## Compatibility and migration

Additive. Graph schema, event schema, store format and existing routes are unchanged. `tarmind` gains one internal
subcommand for the check. The canonical spec's CLI section is updated by the implementing PR, not by this one.

## Validation

The acceptance criteria of F3.13, against a stand-in agent CLI, and one recorded session with a real CLI
(F3.13-AC10).
