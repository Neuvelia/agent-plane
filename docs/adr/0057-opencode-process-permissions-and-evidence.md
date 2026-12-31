# ADR-0057 - OpenCode adapter: process permissions and evidence

**Status:** accepted (owner, 2026-11-30: D1-D4 = A on issue #266). The protocol
assumptions below and the JSON event record shapes are **assumed** from the issue plan and the public description of
`opencode run` and have **not** been exercised against a running CLI. They are confirmed or changed by the spike in
`docs/validation/F1.2g-opencode-spike.md` (NOT RUN); every change lands here as an amendment.
**Date:** 2026-11-30

> Since ADR-0090 the app is English only: read "PL/EN" below as historical.

> Later: [ADR-0101](0101-secret-references-on-agent-nodes.md) (accepted 2026-12-31) also lets `secret_env` carry this login key.

## Context

ADR-0009 and ADR-0034 fix a provider-neutral Agent adapter interface. ADR-0010 fixes the process, permission and
evidence invariants for Codex; ADR-0051 maps them to Claude Code and, in section 4, makes the Git control-file guard an
invariant of every adapter whose agent can write files; ADR-0053 and ADR-0054 map them to the Cursor and Gemini CLIs.
F1.2g adds OpenCode (`opencode run`), which is provider-neutral (Anthropic, OpenAI, Google, xAI, local models) and so is
also the path to models without a first-party CLI. It reuses the pieces extracted by #261: the private directory in
`internal/agent/cliproc`, the shared guard in `internal/gitstate` behind the adapter's `Workspaces` port, and the adapter
table.

OpenCode differs from the other adapters in ways that shape this ADR:

- `opencode run` **auto-approves every permission** it is not told to deny. The config precedence is therefore the whole
  boundary, and the CLI merges project config (`opencode.json`, `.opencode/`) from the working directory and, by its
  documentation, from parent directories.
- The model is chosen per invocation (`--model PROVIDER/MODEL`), and the graph has no model field.
- There is no result record: the stream ends with the last step, and the result is that step's text.
- A tool call is one record written when the call completes, not a start/finish pair.

## Decision

### D1-D4 (accepted by the owner, 2026-11-30)

The owner accepted the recommended option A of each decision of issue #266 on 2026-11-30. The protocol details below stay
pending the spike.

| ID | Decision |
| --- | --- |
| D1 | A native adapter `opencode` in `internal/agent/opencode`, not a profile of the generic jsonl-cli adapter (#226) or ACP (#224). The option also says to remove the OpenCode profile from #226; that issue is unimplemented, so this is only noted here and #226 is not edited. |
| D2 | One model per run from `agentplane run --opencode-model PROVIDER/MODEL`; no graph schema change. The value is validated strictly (`ValidateModel`) and passed as one argv element. |
| D3 | A private `OPENCODE_CONFIG` with edit allow, bash deny, webfetch deny and no MCP or plugins; a run fails with `opencode_config` when the workspace, or a parent directory of it, holds config that could override it. |
| D4 | Authentication through the provider key named in the node's `environment_refs` (`ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, `XAI_API_KEY`, ...). `opencode auth login` storage in the real `HOME` is not used. |

Adapter ID `opencode`, equal to the new capability row; error-code prefix `opencode_`.

### Invocation (assumed protocol)

```text
opencode run                     # prompt on stdin, no positional message
  --format json                  # JSON event stream, one object per line
  --model PROVIDER/MODEL         # validated, from --opencode-model
```

`cmd.Dir` is the validated workspace. The task, advisory `allowed_paths`, `context_refs` and correction feedback go on
stdin as untrusted data, never in argv. The environment is exactly the named `environment_refs` values plus a private
`HOME`, `OPENCODE_CONFIG=<HOME>/agentplane/opencode.json`, `OPENCODE_DISABLE_AUTOUPDATE=1`,
`OPENCODE_DISABLE_DEFAULT_PLUGINS=1` and `OPENCODE_DISABLE_LSP_DOWNLOAD=1`. `environment_refs` may not name `HOME`, any
`OPENCODE_*` variable (so `OPENCODE_PERMISSION`, `OPENCODE_CONFIG_DIR` and `OPENCODE_CONFIG_CONTENT` never reach the
child) or any `XDG_*` variable (which would move the CLI's global config out of the private `HOME`). The adapter writes
the config file, mode 0400, before the child starts:

```json
{"permission":{"bash":"deny","edit":"allow","webfetch":"deny"},
 "tools":{"bash":false,"task":false,"webfetch":false},
 "mcp":{},"plugin":[],"share":"disabled","autoupdate":false,"formatter":false,"lsp":false}
```

`formatter` and `lsp` are off because both run external commands after an edit. `task` (subagents) is off because a
subagent's permissions are not pinned by this file. `opencode serve` and `--attach` are not used: no listener.

**Assumptions to confirm (spike):** that `run` reads the whole prompt from stdin without a positional message; the
`--format json` record shapes; that `OPENCODE_CONFIG` outranks the project config; every config key and that unknown keys
do not break validation; that `deny` makes a call end with status `error` without running; the built-in tool names; the
`OPENCODE_DISABLE_*` names; and that the file tools cannot write outside the workspace (so they cannot reach the private
directory). The adapter cannot protect the config file beyond mode 0400; it compares the file with the bytes it wrote
after the run, on every exit path, and a difference is `opencode_config`.

### OpenCode-to-Codex invariant mapping

| Codex invariant (ADR-0010) | OpenCode |
| --- | --- |
| `--ask-for-approval never` | `opencode run` approves whatever is not denied; the private config denies `bash` and `webfetch`, disables `bash`, `webfetch` and `task`, and allows only edits; never `--dangerously-skip-permissions` |
| `--sandbox workspace-write` | no adapter-controlled OS sandbox; the permission and tool settings above plus an allowlist check of every tool record (a completed call of any tool outside the file tools is `opencode_config`), so v1 agents have file tools only |
| `--ignore-user-config` | a private `HOME` (global config, data, `auth.json`, cache and state are private) with the adapter's own `OPENCODE_CONFIG`; `OPENCODE_*` and `XDG_*` refs are refused; a workspace holding `opencode.json`, `opencode.jsonc`, `.opencode` or `.env`, or a parent directory holding `opencode.json`, `opencode.jsonc` or a non-installer `.opencode`, is rejected (`opencode_config`) |
| `--ephemeral` | the private `HOME` is removed after the run, so no session, auth or cache survives; `share: disabled` keeps sessions off opencode.ai |
| `--output-schema` + `--output-last-message` | no schema flag: the result is the text of the last finished step after its last tool call, exactly one JSON object `{summary, artifacts}`, validated strictly |
| `--json` | `--format json` |
| `--no-daemon` | no `serve`, no `--attach`, no `--port`: no listener |
| never widen the sandbox | never `--dangerously-skip-permissions`, `--attach`, `--share`, `--port`, `serve`, a key flag or task text; `OPENCODE_PERMISSION` is never inherited; a test pins the whole argv and environment |

Detection follows the other adapters: an absolute executable `Binary`, `--version` (a single dotted version token,
assumed) and `run --help` probes for the required flags (`--format`, `--model`), 10 seconds each, in a fresh private
`HOME` with the fixed switches and no `environment_refs`, Darwin and Linux only. A missing required flag fails closed
(`opencode_unsupported_capability`). No minimum version is enforced until the spike sets one. Detection needs no model.
A script-based install (`#!/usr/bin/env node`) cannot pass `Detect` because probes run without `PATH`.

### Result, progress and evidence

- Required result: the text of the last finished step after its last tool call, exactly one JSON object with a non-empty
  `summary` and `artifacts` whose `ref` values are non-empty, validated with the shared `UniqueJSON`. A step's text
  becomes the result when its `step_finish` arrives; a later `text` or `tool_use` record withdraws it. A missing,
  malformed, oversized or unfinished result, an `error` record, or any stdout line that is not one unambiguous JSON object
  fails with `opencode_result` and accepts no outputs.
- An `error` record whose `error.name` is `ProviderModelNotFoundError` or `ProviderAuthError` (assumed) is
  `opencode_model`, ahead of the exit status but not of a caller cancellation. Only the name is read; the provider's
  message never is. A nonzero exit is `opencode_process_exit`.
- Progress is a projection onto the existing F1.3 event types: the first `step_start` to `status session_started`; text
  to `text_delta`; an allowed tool to `tool_call_started` + `tool_call_finished`, or `file_changed` (`provenance:
  reported`, only `edit`, `write`, `multiedit` with a path confirmed inside the workspace); a rejected `bash` call to
  `command_started` + `command_finished` (`failed`, no command text); a `step_finish` that sets the result to `status
  turn_completed`. **No new event types and no event schema bump.** Reasoning, tool inputs and outputs, `error` records,
  stderr, provider error text and task text are never projected.
- Tool allowlist: `read`, `edit`, `write`, `multiedit`, `patch`, `glob`, `grep`, `list`, `todowrite`, `todoread`
  (assumed names). A tool record of any other name (Shell, web fetch, subagent, MCP, unknown) counts as not run only with
  status `error`; any other status, including `pending`/`running` (a call left without completion), or a record whose
  tool name is missing or invalid, is `opencode_config` and cancels the child. Unknown kinds fail closed.
- Oversized records: a record over 1 MiB is skipped without buffering and classified from its first 4 KiB, where the
  `type` key and a tool record's `part.tool` are assumed to lie. Reasoning and step records are dropped; a text record
  spoils its step; a tool record of an allowed tool is dropped; a tool record of any other or an unreadable name is
  `opencode_config`; anything else is `opencode_result`. A denied call therefore cannot hide in a skipped record.
- Changed files come from the Git snapshot before and after, never from tool-reported paths.
- `node_evidence` records `adapter_id = "opencode"`. New diagnostic codes: `opencode_detection`,
  `opencode_unsupported_platform`, `opencode_unsupported_capability`, `opencode_environment`, `opencode_workspace`,
  `opencode_git`, `opencode_start`, `opencode_shutdown`, `opencode_cancelled`, `opencode_process_exit`,
  `opencode_result`, `opencode_config`, `opencode_model`. All are additive values of existing fields.
- `Usage` and `RawMetadata` are `nil`; the `step_finish` token and cost fields are ignored until F3.10.
- Cancellation uses `internal/proctree`; descendants are in the group.

### Workspace configuration

The checks run before the child starts and again after it ends, on every exit path (the Git guard keeps precedence, then
this check, then the private config file check):

- In the workspace root: `opencode.json`, `opencode.jsonc`, `.opencode` (project agents, commands, plugins, custom tools,
  config) and `.env` (assumed to be loaded into the CLI's environment by its runtime, so it could redirect the provider).
- In every parent directory up to `/`: `opencode.json`, `opencode.jsonc` and `.opencode`, except a `.opencode` that holds
  only the installer's `bin` directory (the default install location `~/.opencode/bin`). The CLI is documented to merge
  project config from parent directories; whether it stops at the Git worktree root is a spike item, so the adapter walks
  to `/`.

**Home-directory configuration (owner decision A, 2026-11-30).** The CLI always runs with a private `HOME`, so it does
not read the real user's home-level configuration through `HOME`. When the ancestor walk reaches the real user's home
directory (supplied by the composition root, `cmd/agentplane`, symlinks resolved), it skips that CLI's user-level
entries there, the entries the CLI reads from `$HOME`: `.opencode` (the global agents, commands, plugins and config
directory next to the installer's `bin`). The global `~/.config/opencode` directory is not a checked entry at all; the
private `HOME` and the refused `XDG_*` refs keep the CLI from it. Every other entry in the home directory (here
`opencode.json` and `opencode.jsonc`), every other ancestor (including a `.opencode` with more than `bin`), and the
workspace root itself, even when it is the home directory, still fail closed. An unknown home skips nothing.
**Residual risk:** the skip is safe only if the CLI does not reach the real home by another path (its own ancestor
lookup, an absolute path, or a variable other than `HOME`); the spike must confirm this, and otherwise a skipped
directory could steer the run. For this CLI the risk is concrete: its upward lookup of `.opencode` directories from the
working directory may itself load `<real home>/.opencode` for a workspace under the home directory. The walk compares
symlink-resolved paths, so a symlinked workspace or bound cannot step past its boundary.

`AGENTS.md` and other instruction files are untrusted context: the prompt says so and nothing is trusted from them.

### Git control files

The invariant of ADR-0051 section 4 applies unchanged: the adapter runs the shared guard around the child, on every
outcome, and reports a change as `opencode_git`, ahead of the run's own failure. The guard reaches the adapter as
`agent.GitGuard` through `Workspaces.GitGuard`.

### CLI contract

`agentplane run --adapter opencode --opencode-bin ABSOLUTE_PATH --opencode-model PROVIDER/MODEL --redact-env PROVIDER_KEY`,
repeatable next to the other adapters; ADR-0058 makes `--redact-env` mandatory for every set variable in
`environment_refs`, so `run` refuses to start when the provider key is set and not named. The adapter table gains an optional per-row `option` (one extra required `run` flag with its validator)
so the model flag, its validation and the remedies derive from the OpenCode row; rows without an option are unchanged.
`serve --opencode-bin` is detection only and has no `--opencode-model`. A new `opencode` row in `capability.AgentCLIs`
reports the CLI as `agent_cli` when unconfigured, and as `agent_adapter` when `--opencode-bin` is given. This extends the
fixed tool list the F2.11 spec names (`git`, `codex`, `claude`, `cursor-agent`, `gemini`, `shell`, `docker`) by `opencode`
after `gemini`, the one-line addition ADR-0025 anticipates; the desktop gets its PL/EN name and texts. The graph schema
is unchanged. No bundled graph template is added (template rules S3 and S7 would need their own ADR, as ADR-0052 did).

## Alternatives considered

- **Profile of the generic jsonl-cli adapter (#226) or ACP (#224):** no place for the config file, the ancestor config
  check, the tool allowlist or the step-based result. Rejected (D1).
- **Per-node `config.model` in the graph (D2 B):** a graph schema change; deferred to its own ADR if wanted.
- **Accept workspace config and document it (D3 B):** with an auto-approving CLI the workspace could re-enable Shell.
  Rejected.
- **`opencode auth login` storage in the real `HOME` (D4 B):** breaks the private `HOME`; rejected.
- **`opencode serve` with `--attach`:** a loopback listener and a separate lifecycle; out of scope.

## Consequences

### Positive

- Same neutral interface, event vocabulary, evidence model and cancellation semantics as the other adapters, and a path
  to providers without their own CLI.
- A denied tool that runs, stays unfinished or hides in an oversized record fails the run.

### Negative / trade-offs

- v1 agents cannot run commands; a Shell or test Gate node after the agent covers that in the graph.
- A workspace that commits `opencode.json`, `.opencode/` or `.env`, or one below a directory holding OpenCode config,
  cannot be used until it is removed.
- Everything protocol-specific is an assumption until the spike. If `OPENCODE_CONFIG` does not outrank the project config,
  only the configuration check, the tool allowlist and the Git guard stand between the workspace and widened permissions.
- A model that writes text before the JSON object in the same step fails the run.
- Many providers means many key names: no key is redacted unless `--redact-env` names it.

### Open risks (trust boundary unknowns)

- Whether OpenCode reads configuration from places the check does not cover: `~/.opencode` in the real home (skipped by
  the ancestor walk under owner decision A because the private `HOME` hides it; the CLI's own upward lookup may still
  reach it), nested `.opencode` directories below the workspace root,
  `.claude/` skills or other tool directories, or a global config path chosen by a variable other than `HOME`/`XDG_*`.
- Whether the file tools accept paths outside the workspace (the `external_directory` permission is not set because its
  key is not confirmed); a write outside the workspace is not detected except for the Git control files and the private
  config file.
- Whether the `.env` load also happens in parent directories.
- Whether the first 4 KiB of a tool record always hold its tool name (else an oversized allowed call fails the run, which
  is safe but noisy).

## Compatibility and migration

No graph, event schema or interface change. New CLI flags are opt-in; Codex, Claude Code, Cursor, Gemini and Shell
behavior is unchanged. The capability report gains an `opencode` row (an additive row in version 1).

## Validation

- Deterministic: fake CLI tests mapped in `docs/features/F1.2g-opencode-adapter.md`.
- Pending spike: `docs/validation/F1.2g-opencode-spike.md` (NOT RUN).
- Pending real smoke: AC10 (`docs/validation/F1.2g-opencode-smoke.md`, NOT RUN template). Without it F1.2g stays
  `in_progress` in the roadmap registry.
