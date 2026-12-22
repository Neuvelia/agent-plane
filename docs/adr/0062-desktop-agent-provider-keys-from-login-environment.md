# ADR-0062 - Provider keys for desktop-started agent runs come from the login environment

**Status:** accepted (owner, 2026-12-03, #283 D2=A); decisions 1 and 7 amended by ADR-0080 (2026-12-22, #385)
**Date:** 2026-12-03
**Related:** ADR-0019 (sidecar), ADR-0023 (redaction list for recorded values), ADR-0029 (F3.8 secret references),
ADR-0051 D6 and ADR-0053 to ADR-0057 (adapter authentication through `environment_refs`), ADR-0058 (`environment_refs`
must be redacted), ADR-0060 (`serve` executes Agent nodes), F3.9 (secret providers, keychain),
`docs/features/F2.14-agent-nodes-in-desktop.md`

## Context

Every CLI adapter authenticates with a provider key that the Agent node names in `config.environment_refs`
(`ANTHROPIC_API_KEY` for Claude Code, `XAI_API_KEY` for Grok Build, and so on). The adapter copies only those values
from the runner's process environment into the agent process (`internal/agent/*/env.go`). ADR-0058 requires each
such name that is set to be redacted, or the run is refused.

When F2.14 runs Agent nodes in the sidecar (ADR-0060), the keys must reach the sidecar's process environment.
Facts that bound the decision, read in the code on 2026-12-03:

- Electron main starts the sidecar with `spawn(binary, args, {stdio})` and no `env` option
  (`desktop/electron/main.cjs`). The sidecar therefore inherits main's whole environment, including any provider key
  main happens to have.
- Shell nodes and `test_command` checks can read any variable named in their `env_allowlist` from the sidecar's
  environment (`internal/shell/executor.go`, `internal/gate/test_command.go`). F3.8 `env` secret references for Shell
  nodes also read it.
- `serve --redact-env NAME` refuses to start when NAME is not set (`redactionsFromEnv`). Electron main already passes
  only set names, and it reports the unset ones to the renderer by name (`desktop/electron/recording.cjs`).
- Redaction masks the raw value as a byte substring (`--redact-env`). Only F3.8 resolved secrets also get hex,
  percent and Base64 forms (ADR-0029).
- An app started from the macOS Finder, Dock, Spotlight or a login item is started by `launchd`. It inherits the
  user's `launchd` environment, which has `HOME`, `USER`, `SHELL`, `TMPDIR`, `LANG` and a short `PATH`. It has none
  of the variables exported in `~/.zshrc`, `~/.zprofile`, `~/.bash_profile` or `~/.profile`. ADR-0025 already notes
  the short `PATH`. On Linux, a desktop launcher gets the graphical session's environment. That usually includes
  `~/.profile` and `environment.d`, depending on the display manager, but not `~/.bashrc`.

The owner chose D2=A on #283: keys come from the login environment as the app sees it. The sidecar starts with
`--redact-env` for every name a configured adapter may need. The UI shows which names are set, never values. A
keychain provider (D2=B) waits for F3.9, and a key field stored by the app (D2=C) was not chosen.

## Decision

1. **Source.** The "login environment" is Electron main's own process environment (`process.env`), exactly as the
   operating system gave it to the app. Main does not run a login shell, read shell startup files, read a dotenv file
   or ask the keychain. On macOS, an app started from the Finder or the Dock therefore does **not** see variables
   exported only in shell startup files. This is a known limitation of v1, with the remedies in decision 7.
2. **Provider names are owned by the engine.** Each row of the adapter table (`cmd/agentplane/adaptertable.go`)
   gains `providerEnv`, the authentication variable names its adapter ADR documents:

   | Adapter | `providerEnv` | Source |
   | --- | --- | --- |
   | `codex` | none | ADR-0010: Codex gets only what its node lists; `HOME` or `CODEX_HOME` are listed by the user |
   | `claude` | `ANTHROPIC_API_KEY`, `CLAUDE_CODE_OAUTH_TOKEN` | ADR-0051 D6, amended by ADR-0081 (2026-12-22) |
   | `cursor-agent` | `CURSOR_API_KEY` | ADR-0053 |
   | `gemini` | `GEMINI_API_KEY` | ADR-0054 |
   | `grok` | `XAI_API_KEY` | ADR-0055 |
   | `copilot` | `COPILOT_GITHUB_TOKEN`, `GH_TOKEN` | ADR-0056 D2 |
   | `opencode` | none; the key depends on the chosen provider, so the user lists it | ADR-0057 D4 |

   Changing a row means amending that adapter's ADR and the row together. The union of all rows is the **provider
   catalogue**. A new read-only command `agentplane adapters --json` prints the table as names only:
   `{version: 1, adapters: [{id, display, bin_flag, option: {flag, placeholder} | null, provider_env: [...]}]}`.
   It runs no adapter, reads no environment value and writes nothing. Electron main runs it from the sidecar
   binary before each sidecar start, with an empty environment, a 10 s bound and a 64 KiB output cap. The desktop
   therefore keeps no copy of the names. (Amended by the owner decision of 2026-12-20 below, superseding option C:
   one copy of the names only, `desktop/electron/knownProviderEnv.json`, pinned to the table by a Go test and used
   only to remove them when this read fails.)
3. **Extra names per adapter.** In Settings, Agents, the user can list up to 16 more variable names per adapter.
   Names match `^[A-Za-z_][A-Za-z0-9_]{0,127}$`, the rule of `recording.cjs`. Examples are `OPENAI_API_KEY` for an
   OpenCode model, or `HOME` for a Codex graph. The names are stored, without values, in the desktop's agent config
   next to the binary path (ADR-0060, D1). They are not stored in a graph or sent to the renderer with a value.
4. **Agent environment names.** For an adapter that is **configured** (its binary is passed to `serve`,
   ADR-0060 decision 1), its agent environment names are its `providerEnv` plus its extra names. Nothing else is an
   agent environment name.
5. **What the sidecar inherits.** Electron main starts the sidecar with an explicit environment: main's environment
   without every provider-catalogue name, plus, for each agent environment name of a configured adapter, main's value
   when the name is set. Extra names are never removed from the environment: they may name ordinary variables
   such as `HOME` that Shell nodes need. They are only redacted. A key in the catalogue therefore reaches the
   sidecar only while an adapter that needs it is configured. This also applies to Shell nodes, which can read it
   through `env_allowlist` only while it is there and redacted.
6. **Redaction.** For each agent environment name that is set, main passes `serve --redact-env NAME`, removing
   duplicates with the names of the "Record run values" list (ADR-0023). A name that is not set is not passed, so it
   delivers nothing and the sidecar still starts. ADR-0058 then holds in `serve` (ADR-0060 decision 4.1): an Agent
   node naming a set variable outside the redaction set is refused before the run exists, and the refusal names the
   variable. Redaction is raw-value and best effort (ADR-0029). A node that prints an encoded key, or a Shell node
   that sends one over the network, is not prevented before F3.9.
7. **What the UI shows, and the remedy.** Main computes, for each agent environment name, only whether it is set in
   main's environment. The renderer receives `{name, set}` pairs and never a value. Settings, Agents and the New run
   confirmation summary show "set" or "not set in the app's environment". For a name that is not set, the UI explains
   that the app reads keys only from the environment it was started with, and that changes apply after a restart of
   the app. It names the remedies:
   - macOS: `launchctl setenv NAME "$VALUE"` in a terminal, then restart the app. This sets the variable for every
     app the user starts afterwards, until logout. Read the value without echoing it, for example with
     `read -rs VALUE`, so it does not land in shell history. Or start the app's executable from a terminal where the
     variable is exported (`/Applications/<app>.app/Contents/MacOS/<app>`).
   - Linux: export the variable in the graphical session (`~/.profile` or `~/.config/environment.d/*.conf`), log in
     again, or start the app from a terminal where it is exported.

   The UI never asks for a value and never offers to store one.
8. **Freshness.** The sidecar sees the environment it was started with. Main reads its own environment, which does
   not change while the app runs, so a newly exported key applies only after an app restart. A changed extra name or
   adapter applies after a sidecar restart (ADR-0060 decision 6).
9. **Nothing is persisted or logged.** No value is written to the desktop config, a graph, an event, the run store,
   argv, the renderer or a log. The sidecar's stderr is not forwarded (as today).

## Alternatives considered

### Alternative A: resolve the login shell's environment (`$SHELL -l -i -c env`)

Pros:

- Finds keys exported in shell startup files on a macOS GUI start; some editors do this.

Cons:

- Runs the user's startup files inside the app: interactive prompts, slow plugins and output on stdout can hang or
  corrupt the read, and the app's trust layer starts executing user scripts.
- It reads every variable in order to keep a few.

Rejected for v1. It stays an option for a later ADR if the remedies prove insufficient.

### Alternative B: OS keychain first (#283 D2=B)

Pros:

- No key in any process environment until needed; works on a macOS GUI start.

Cons:

- It is the F3.9 secret-provider design, and F2.14 would wait for it.

Deferred to F3.9 by the owner. When F3.9 adds a keychain provider for Agent nodes, it replaces decision 1 for the
names it covers.

### Alternative C: a key field in Settings stored by the app (#283 D2=C)

Rejected: it puts a secret in the desktop's config file, against AGENTS.md and #283's constraints.

### Alternative D: keep inheriting main's whole environment

Pros:

- No change in Electron main.

Cons:

- A provider key would be readable by every Shell node, even when no adapter that needs it is configured.

Rejected: D2=A limits inheritance to the names a configured adapter may need.

Owner decision (2026-12-20, PR #340, option C): decision 5 needs the table from decision 2. When
`agentplane adapters --json` fails, times out or exceeds its cap, main starts the sidecar with no adapter and with
its own environment unchanged; it keeps no cached table and does not refuse to start. This is an accepted gap: in
that state a catalogue key set in the app's environment stays in the sidecar's environment, unredacted, and Shell
nodes can read it through `env_allowlist`, while no Agent node can start. A cached last-known table and refusing to
start were rejected.

Owner decision (2026-12-20, later the same day; supersedes the option C note above): the safe default. When the
table read fails, main still removes every provider-catalogue name from the sidecar's environment, as decision 5
would with a table and no adapter configured; the sidecar starts with no adapter, with no cached table and no refusal
to start. Reason: under option C an unredacted catalogue key stayed in the sidecar where Shell nodes could read it
through `env_allowlist`. To name the catalogue without the table, the desktop keeps one copy of the names only (not
of the table): `desktop/electron/knownProviderEnv.json`, used only when the read fails. This narrows decision 2's
"keeps no copy of the names": the engine's table stays the source of truth, and
`cmd/agentplane/knownproviderenv_test.go` fails when the copy and the table's `providerEnv` union diverge, so a
changed row must update the copy in the same change.

Amendment (2026-12-22, owner decisions on #385, ADR-0080): decision 1 is amended and Alternative A is adopted. For
the agent environment names of configured adapters that main's own environment does not set, main also asks the
person's login shell (`$SHELL -l -i`, 5 s, only those names); main's environment wins, a failed read leaves the
names not set with a reason code shown in the UI, and every other decision of this ADR (stripping, redaction,
`{name, set}` only) applies to those values too. Decision 7's remedies change accordingly: export the variable in
the shell's startup file first, `launchctl setenv` and a terminal start as overrides. The text above is kept as
decided on 2026-12-03; ADR-0080 is the current rule where they differ.

## Consequences

### Positive

- No key is typed into, stored by or shown by the app. Every delivered key is redacted, or the run is refused.
- The provider names live in the engine's adapter table, and the desktop reads them; its fallback copy of the names is pinned to the table by a test.
- A catalogue key leaves the sidecar's environment when its adapter is not configured.

### Negative / trade-offs

- On macOS, a key exported only in `~/.zshrc` is not seen when the app is started from the Finder. The user must use
  a remedy from decision 7. This is the main usability cost of v1.
- A Shell graph that read a catalogue key (for example `ANTHROPIC_API_KEY` through `env_allowlist`) without that
  adapter configured loses it when run from the desktop. The CLI is unchanged.
- Redacting `HOME` for Codex graphs masks paths in traces (ADR-0058).
- A new CLI command (`agentplane adapters --json`) becomes a documented contract.
- The desktop's fallback copy of the catalogue names must change with any `providerEnv` row; the Go test fails until
  it does. A desktop paired with a sidecar binary from another build still follows that binary's table whenever the
  read succeeds.

## Compatibility and migration

Graph schema, event schema, store and API are unchanged. `agentplane run` and `serve` read the environment as
before. The new command is additive. The desktop config gains a per-adapter list of extra names (ADR-0060 owns the
file). The "Record run values" redaction list keeps its meaning.

## Validation

Planned in F2.14:

- Go: `agentplane adapters --json` matches the table and contains no value; every row's `providerEnv` is checked
  against a test that names its ADR source.
- Go: `desktop/electron/knownProviderEnv.json` equals the table's `providerEnv` union
  (`cmd/agentplane/knownproviderenv_test.go`, owner decision of 2026-12-20).
- Electron main (unit): the sidecar environment drops catalogue names of unconfigured adapters and keeps configured
  ones that are set; extra names are never dropped; `--redact-env` for each set name, without duplicates; unset
  names are reported by name only; a marker value never reaches the renderer bridge, a log or the config file.
- e2e with a fake adapter CLI: the key reaches only the node that names it and appears in no event, store record or
  UI surface.
