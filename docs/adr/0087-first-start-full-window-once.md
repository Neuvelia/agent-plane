# ADR-0087 - First start: the whole window, once, with agents connected in place

**Status:** accepted (owner, 2026-12-27)
**Date:** 2026-12-27
**Features:** F2.11 (onboarding), F2.14 (agents in the desktop)
**Amended by:** [ADR-0089](0089-agent-templates-name-no-agent.md) (2026-12-27): decision 7, which agent graph is offered.
**Amends:** ADR-0048; F2.11 requirements 9 to 11; the About text of F2.5c requirement 8. No API, event, graph or
storage change.
**Related:** ADR-0025, ADR-0062, ADR-0081, ADR-0088

> Since ADR-0090 the app is English only: the setup header has no language switch.

## Context

ADR-0048 made setup a four-step screen inside the application: the sidebar stayed, a "Welcome and setup" entry led
back to it, and the steps showed the raw capability report and the CLI command for agent nodes. The owner's review
(2026-12-27) found that it does not feel like a first start, that its wording reads as written by a machine, that the
report does not say what to do, and that the CLI step is not something a person needs.

## Decision

1. Setup takes the whole window: no sidebar, profile row or global bar, and the command palette and app shortcuts do
   nothing while it is open. Its header has an English / Polski switch.
2. It is shown once. Finishing or skipping ends it; there is no entry to it in the sidebar or the palette
   (`agentplane.welcome.v1` is unchanged). What it reported stays available in Settings: agents in Agents, Git and the
   engine version in About.
3. Three steps: Welcome, Connect your AI agent, Choose your first graph. The CLI step is removed.
4. The second step has one row per agent with one state and at most one action: connected (none), installed
   (Connect, ADR-0088), not installed (How to install), key missing (How to add the key), or one sentence with the
   step that fixes it. The app never runs an install command, downloads anything or opens a web page: it shows the
   command with Copy. The commands are one typed table in the renderer with the date they were read.
5. The sign-in help names only what Tarmind's adapter passes to the agent, not what the vendor's tool accepts. Whether
   a key is missing is decided by the same rule as in Settings (`missingKeys`).
6. Git and other parts of the computer are mentioned only when something is wrong. The full report is under a closed
   "Technical details" with Copy. On Windows the step is titled "AI agents on Windows" and holds one message, with
   no subtitle that asks to connect one. Settings, Agents says the same message once above its cards, shows only
   the agents with a program chosen earlier, and offers only Disconnect for them.
7. The last step offers only graphs that run on this computer. The one agent graph is Claude Code's, and only when
   Claude Code is connected and `ANTHROPIC_API_KEY`, the key the template names, is set. No Codex graph is offered:
   the bundled Codex templates leave `HOME` out on purpose, so a first run would likely stop at sign-in. Blank and
   "Open a file" are always there.
8. "Nothing is sent anywhere" is removed: agents send what they work on to their vendors.

## Alternatives considered

### Keep the sidebar and the entry

Rejected by the owner: a setup that sits inside the app and can be reopened reads as a mock-up.

### Install agents from the app

Rejected, as in ADR-0088: it needs network access and runs a vendor's installer with the person's rights.

### Keep the capability list as the second step

Rejected. It names states ("missing", "not configured") without a next step.

## Consequences

- A person who skipped setup finds agents in Settings, Agents; the graph choice is reachable as New graph.
- The install commands can go out of date; they are dated and in one place.
- Only a command whose program passes the adapter's `Detect` is shown, today Claude Code's. The npm programs of Codex,
  Gemini CLI and GitHub Copilot CLI need `node` on PATH, which the adapters do not pass (ADR-0054, ADR-0056); for
  them, Cursor CLI, Grok Build and OpenCode the row points to the vendor's instructions and asks for a standalone
  program.
- F2.11 requirement 11's table still describes the report texts, which Settings, Agents shows; its wording now lives
  in the language files.

## Compatibility and migration

A person who already finished setup does not see it again.

## Validation

`desktop/test/setup.test.tsx`, `desktop/test/setup-dom.test.tsx`, `desktop/test/capabilities.test.tsx`; the
`screens-welcome--*` stories.
