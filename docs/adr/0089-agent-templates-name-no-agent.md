# ADR-0089 - Agent templates name no agent; the person's choice fills it in

**Status:** accepted (owner, 2026-12-27)
**Date:** 2026-12-27
**Features:** F2.12 (graph templates), F2.11 (setup)
**Amends:** F2.12 requirement 7; ADR-0087 decision 7, only for which agent graph setup offers; ADR-0052 (rules S3
and S7, and its `fix-issue-claude` template).
**Related:** ADR-0020, ADR-0058, ADR-0062, ADR-0081

> Since ADR-0090 the app is English only: decision 5 no longer renames a new draft.

## Context

The five agent templates named Codex, and `fix-issue-claude` was a copy of `fix-issue` for Claude Code. A person
with another agent had to edit the file, and the names on screen spoke of one product. The owner asked for graphs
with better names that are not aimed at one kind of AI.

## Decision

1. A bundled agent template has `adapter: ""` marked `# FILL:`, listed in the index `placeholders`, and names no
   product. The index `requires` uses one neutral value, `agent`. An unedited file reports one diagnostic for the
   agent node, `E_NODE_CONFIG_INVALID` at `nodes.<id>.config`. `fix-issue-claude` is removed.
2. "New graph" offers "AI agent" next to "Repository": the connected agents, and "Choose later". One connected
   agent is preselected. The choice becomes `set_config` edits of the new draft: `adapter` and, when what the agent
   needs is set up, `environment_refs`. The engine validates them; the renderer parses no YAML.
3. `environment_refs` holds at most one name, never a value, taken from the agent's row in Settings:
   - an agent with provider names (ADR-0062 decision 2) gets exactly one, the first that is set, in the engine's
     order. For Claude Code with both names set this is `ANTHROPIC_API_KEY`: the adapter refuses both (ADR-0081
     decision 3), the CLI itself prefers the API key, and that mode has no account-token guard;
   - OpenCode gets the name the person listed for it when exactly one listed name is set, not counting the names its
     adapter reserves. With several set it gets none, and the notice asks the person to choose: each key is another
     provider's account, and the app cannot tell which one the graph should use (owner, 2026-12-27);
   - Codex gets `HOME` or `CODEX_HOME` only when the person listed that name for Codex in Settings. With both
     listed and set it gets `CODEX_HOME` alone, which names Codex's own folder and not the home folder. Codex signs in
     from a folder, and its templates deliberately named no folder (F1.2). Listing the name in Settings is the
     person saying that Codex may be given it; the app never adds it by itself. ADR-0058 then masks its value in
     the trace.
   When no name is filled in, the graph is still created and a short notice says what is missing or left to choose.
4. Setup's last step offers `fix-issue` when a connected agent has what it needs, and fills that agent in. With
   several it takes the first, in the order of setup's second step. The rest of ADR-0087 stands.
5. Every graph has one title, used by the picker and setup. The file's `name` is the English title, and a draft
   made in another language gets the title through the existing `set_name` edit.
6. Rules S3 and S7 (F2.12 requirement 6): a bundled template names no adapter and no `environment_refs`. A filled
   draft names an adapter of the engine's table and at most one of its sign-in names; tests check each.

## Alternatives considered

### One template per agent

Pros:

- Each file runs from the command line with only the workspace to fill.

Cons:

- Five graphs times seven agents, and the list would be about products instead of tasks.

### The app fills in an agent without asking

Rejected. With several agents connected, which one is called, and billed, is the person's decision.

### Add `HOME` for Codex by itself

Rejected. It would hand a folder with sign-in data to an agent process without the person having said so.

## Consequences

- A template run from the command line needs `adapter`, `workspace` and the sign-in name filled by hand. The header
  of each file says so.
- A Claude Code draft made with a subscription token names `CLAUDE_CODE_OAUTH_TOKEN` and is subject to the
  ADR-0081 guard.
- The adapters other than Codex are not verified against their real programs (F1.2b to F1.2g spikes NOT RUN), so
  neither is a template filled with them.

## Compatibility and migration

Graph schema, edit operations, events and API are unchanged. Graphs already created keep their text.

## Validation

`cmd/agentplane/templates_test.go` (neutral files, exact diagnostics, every adapter's filled draft through the edit
package, safety rules), `desktop/test/template-agent.test.tsx`.
