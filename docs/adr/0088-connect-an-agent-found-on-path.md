# ADR-0088 - Connect an agent found on PATH after a native confirmation

**Status:** accepted (owner, 2026-12-27)
**Date:** 2026-12-27
**Amends:** F2.14 requirement 1 (a second way a binary path enters `agents.json`); the F2.14 security line "Nothing is
looked up on `PATH` and executed"
**Related:** ADR-0025, ADR-0060, ADR-0062, ADR-0063, ADR-0080, `docs/features/F2.14-agent-nodes-in-desktop.md`

> Since ADR-0090 the confirmation is in English only.

## Context

To use an agent CLI that is already installed, a person had to find its program file by hand in Settings, Agents. The
engine already knows the program is there: it reports `found_on_path` from a stat-only lookup (F2.11 requirement 4a).
It never reports the path, and the renderer must not receive one.

## Decision

1. Settings, Agents offers "Connect" on an adapter the engine reports as found, with nothing chosen, on Linux and
   macOS. The bridge method is `connectFoundAgent(id)`; it carries an adapter id only.
2. Electron main accepts only an id of the engine's adapter table. The command it looks for is that id (a Go test
   pins that id and command are equal for every adapter).
3. Main looks through the absolute directories of the PATH it gives the engine, by `stat` only, for a regular
   executable file. Empty and relative entries are skipped. Nothing is run and nothing is logged.
4. Main shows a native confirmation with the product name and the full path. Cancel is the default button. Only the
   confirm button saves. The saved path then follows the existing rules: `validPath`, `agents.json`, the restart gate.
5. The result has the shape of "choose program", with one more refusal, `not_found`. No path is in any result.

This keeps ADR-0060 (adapters are configured at sidecar start, never through the API) and ADR-0063's rule for paths:
main finds it, the person confirms it, and no path crosses the bridge.

## Alternatives considered

### Install agents from the app

Rejected. It needs network access, runs a vendor's installer with the person's rights and makes the app responsible
for updates.

### Connect without a confirmation

Rejected. A program placed earlier in PATH would be run by one click in the renderer, or by a compromised renderer
with no click at all. The confirmation shows which file will run and is outside the renderer's reach.

### Report the path from the engine

Rejected. ADR-0025 keeps paths out of the capability report.

## Consequences

- One click and one confirmation connect an installed agent.
- A program found on PATH is run by the engine (version check and runs) once the person has confirmed it.
- "Found" does not mean "can start". The search checks only that a regular executable file is there, and the adapters
  probe and run it without PATH. A program that is a script starting with `#!/usr/bin/env node` (an npm install of
  Codex, Gemini CLI or GitHub Copilot CLI; ADR-0054, ADR-0056) usually fails its first check right after Connect.
  Settings, Agents then says that a standalone program is needed.
- The PATH is the app's own. An app started from a desktop launcher may have a shorter PATH than a terminal; then the
  engine does not report the agent as found either, and "Choose program" still works.
- The confirmation's two languages live in Electron main, chosen by the system language, not by the in-app language.

## Compatibility and migration

No change to graphs, events, the engine or `agents.json`.

## Validation

`desktop/test/connect-found-agent.test.ts`, `desktop/test/settings-agents.test.tsx`,
`cmd/agentplane/connect_command_test.go`.
