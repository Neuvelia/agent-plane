# ADR-0054 - Gemini CLI adapter: process permissions and evidence

**Status:** accepted, pending spike (2026-11-30). The owner accepted the recommended option A for decisions D1-D5 on issue
#262 on 2026-11-30. The protocol assumptions below and the `stream-json` record shapes are **assumed** from the issue plan and the
public description of the headless mode and have **not** been exercised against a running CLI. They are confirmed or
changed by the spike in `docs/validation/F1.2c-gemini-cli-spike.md` (NOT RUN); every change lands here as an amendment.
**Date:** 2026-11-30

> Later: [ADR-0101](0101-secret-references-on-agent-nodes.md) (accepted 2026-12-31) also lets `secret_env` carry this login key.

## Context

ADR-0009 and ADR-0034 fix a provider-neutral Agent adapter interface. ADR-0010 fixes the process, permission and
evidence invariants for Codex; ADR-0051 maps them to Claude Code and, in section 4, makes the Git control-file guard an
invariant of every adapter whose agent can write files; ADR-0053 maps them to the Cursor CLI. F1.2c adds the installed
Gemini CLI as the fourth adapter, reusing the pieces extracted by #261: the private directory in `internal/agent/cliproc`,
the shared guard in `internal/gitstate` handed over through the adapter's `Workspaces` port, and the one-row adapter table.

Google moved consumer users from Gemini CLI (`gemini`, Apache-2.0) to the closed-source Antigravity CLI (`agy`): Gemini
CLI stopped serving Google AI Pro/Ultra and free-tier requests on 2026-06-18 and stays usable with an API key or Vertex AI.
Antigravity signs in through a browser OAuth flow, which does not fit a private, throw-away `HOME`.

Gemini differs from the other adapters in three ways that shape this ADR. The permission boundary is a tool allowlist and
exclusion in a settings file, not a deny list over `--force`. The `stream-json` `result` record carries statistics only, so
the final assistant message must be rebuilt from the message chunks. The CLI documents exit codes (42 input error, 53 turn
limit) that tell failure classes apart.

## Decision

### D1-D5 (accepted by the owner on #262, 2026-11-30)

| ID | Decision |
| --- | --- |
| D1 | A native adapter `gemini` in `internal/agent/gemini`, not a profile of a generic adapter (#226, #224): full control of argv, settings precedence and the tool boundary. |
| D2 | The Gemini CLI (`gemini`), not the Antigravity CLI (`agy`). Adapter ID `gemini`, equal to the existing capability row (ADR-0025); error-code prefix `gemini_`. |
| D3 | Authentication through `GEMINI_API_KEY` named in the node's `environment_refs`. Vertex AI variables and browser sign-in are out of v1. |
| D4 | No Shell tool in v1: file tools only, as ADR-0051 D4. Builds and tests stay in Shell or Gate nodes of the graph. |
| D5 | No schema flag: the final assistant message must be exactly one JSON object `{summary, artifacts}`, else `gemini_result`. |

### Invocation (assumed protocol)

```text
gemini -p                        # prompt on stdin
  --output-format stream-json    # JSONL: init, message, tool_use, tool_result, error, result
  --approval-mode auto_edit      # never yolo
  --extensions none              # no extensions
```

No `--model`: the CLI default is used until the spike says otherwise. `cmd.Dir` is the validated workspace. The task,
advisory `allowed_paths`, `context_refs` and correction feedback go on stdin as untrusted data, never in argv. Whether `-p`
without a value reads stdin, or the CLI needs another form, is a spike item. The environment is exactly the named
`environment_refs` values plus a private `HOME` and `GEMINI_CLI_SYSTEM_SETTINGS_PATH` (`<HOME>/system/settings.json`).
The adapter writes that file, mode 0400, before the child starts:

```json
{"tools":{"core":["read_file","read_many_files","list_directory","glob","search_file_content","grep_search","write_file","replace"],
          "exclude":["run_shell_command","web_fetch","google_web_search","save_memory"]},
 "mcp":{"allowed":[]},"mcpServers":{},"telemetry":{"enabled":false},"privacy":{"usageStatisticsEnabled":false},
 "general":{"disableAutoUpdate":true,"disableUpdateNag":true},"security":{"disableYoloMode":true}}
```

**Assumptions to confirm (spike):** the system settings path variable and its precedence over user and workspace
settings (the issue assumes it is the highest), every key and the nested schema, the built-in tool names, that the
allowlist hides every other tool and that exclusion wins over `auto_edit`, that `--extensions none` disables extensions,
and that the CLI's file tools cannot write outside the workspace (so they cannot reach the private directory). The
adapter cannot protect the settings file beyond mode 0400 (a read-only file in a directory the CLI may own); instead it
compares the file with the bytes it wrote after the run, on every exit path, and a difference is `gemini_permissions`.

### Gemini CLI-to-Codex invariant mapping

| Codex invariant (ADR-0010) | Gemini CLI |
| --- | --- |
| `--ask-for-approval never` | `--approval-mode auto_edit` (file edits are approved, nothing else is); never `--yolo`, `-y` or `--approval-mode yolo`; `security.disableYoloMode` in the system settings |
| `--sandbox workspace-write` | no adapter-controlled OS sandbox and no `--sandbox` flag (Docker/Podman/Seatbelt are absent on most machines); the tool allowlist plus the exclusion of Shell, network tools and MCP in the system settings, so v1 agents have file tools only |
| `--ignore-user-config` | a private `HOME` with the adapter's own system settings file; a workspace holding `.gemini/settings.json`, `.gemini/extensions`, `.gemini/commands`, `.gemini/policies`, `.gemini/agents`, `.gemini/skills`, `.gemini/.env` or `.env`, or an ancestor directory holding `.gemini/.env` or `.env`, is rejected (`gemini_workspace_config`); `--extensions none` |
| `--ephemeral` | the private `HOME` is removed after the run, so no session, trust or credential cache survives |
| `--output-schema` + `--output-last-message` | no schema flag: the result is the final assistant message rebuilt from the stream, exactly one JSON object `{summary, artifacts}`, validated strictly |
| `--json` | `--output-format stream-json` (message chunks are joined by the adapter; no partial-output flag) |
| `--no-daemon` | not applicable |
| never widen the sandbox | never `--yolo`, `-y`, `--approval-mode yolo`, a sandbox-disabling override, `--allowed-mcp-server-names` or a key flag; a test pins the whole argv |

Detection follows the other adapters: an absolute executable `Binary`, `--version` (a single dotted version token,
assumed) and `--help` probes for the required flags (`--prompt`, `--output-format`, `--approval-mode`, `--extensions`),
10 seconds each, in a fresh private `HOME` with the fixed adapter environment and no `environment_refs`, Darwin and Linux
only. A missing required flag fails closed (`gemini_unsupported_capability`). No minimum version is enforced until the spike
sets one. A script-based install (`#!/usr/bin/env node`, the npm install) cannot pass `Detect` because probes run without
`PATH`; a standalone binary is needed. This is the first spike item: if the real CLI ships only as a Node script, how the
adapter finds `node` without widening the environment is decided in an amendment to this ADR.

### Result, progress and evidence

- Required result: the final assistant message, exactly one JSON object with a non-empty `summary` and `artifacts` whose
  `ref` values are non-empty, validated with the shared `UniqueJSON` (no code fence, no prose). The stream has no result
  text, so the message is the concatenation of the assistant `message` chunks after the last tool call: a `delta` chunk
  continues the open message, while a complete message, a user message, `init` and every tool record end it. The `result`
  record must have `status: success`. A missing, malformed, duplicated, oversized or damaged message, a failure status or
  a duplicate `result` fails with `gemini_result` and accepts no outputs; stderr stays redacted and out of events. A record
  skipped inside the final message spoils it. Whether the CLI marks message boundaries, and how the final message is
  delimited when text precedes it without a tool call, is a spike item: until then a preface before the JSON fails the run.
- Exit codes (documented, to verify): `0` ok, `1` general or API error (`gemini_process_exit`), `42` input error
  (`gemini_input`), `53` turn limit (`gemini_turn_limit`). A failure `result` status does not cancel the child, so the exit
  status still decides between these codes; a stream rejection (a permission failure) wins over the exit status.
- Progress is a projection of `stream-json` onto the existing F1.3 event types: `init` to `status session_started`;
  assistant text to `text_delta`; `tool_use` and `tool_result` (keyed by `tool_id`, name from the `tool_use`) to
  `tool_call_started/finished`, `file_changed` (`provenance: reported`, only for `write_file` and `replace` with a path
  confirmed inside the workspace) or `command_started/finished` (`run_shell_command`, no command text); `result` to
  `status turn_completed`. **No new event types and no event schema bump.** Reasoning, tool parameters and outputs, the
  task echo (user messages), `error` records, stderr, provider error text and task text are never projected. An oversized
  optional record is skipped without buffering; only an oversized or malformed final message or `result` fails closed. A
  full table of 1024 unfinished tool calls also fails closed.
- The denied-tool check fails closed against the same allowlist the settings write (`tools.core`): any tool name outside it
  is denied, including the excluded ones (`run_shell_command`, `web_fetch`, `google_web_search`, `save_memory`), an MCP or
  extension tool, a renamed built-in or a name never seen before, and an empty or malformed name. A denied call counts as
  not run only for an explicit rejection: a `tool_result` with `status: error` and an `error.type` of
  `tool_not_registered`, `policy_violation` or `permission_denied` (assumed). Any other completion (an `error` of another
  type may be a command that ran and failed), or a denied call with no result at the end of the stream, means a denied tool
  ran or the settings were not honoured: `gemini_permissions`, cancelling the child where the stream still runs (a call still pending only because the run was cancelled does not mask `gemini_cancelled`). A tool_use that cannot be tracked (missing or over-long `tool_id`, a duplicate id, an oversized record) is a permission failure when its name is denied, a `gemini_result` failure on a duplicate id, and makes the next unmatched `tool_result` fail closed; any record other than `error` after a valid result is rejected.
- An oversized record cannot be read, so it could have been the `tool_use` of a denied tool whose result was oversized too
  or never sent. A run with a valid result is accepted only when the oversized records skipped before it are no more than
  the tracked tool calls still open (each can then be the skipped `tool_result` of one of them); otherwise it fails with
  `gemini_permissions`. This fails a legitimate run with an oversized `write_file` call or an oversized assistant chunk
  between tool calls. An unparseable record is not counted (a non-JSON line is more likely CLI noise), and a call whose
  result the CLI never sends leaves one open slot; both are residual gaps until the spike pins the stream.
- Changed files come from the Git snapshot before and after, never from tool-reported paths.
- `node_evidence` records `adapter_id = "gemini"`. New diagnostic codes: `gemini_detection`, `gemini_unsupported_platform`,
  `gemini_unsupported_capability`, `gemini_environment`, `gemini_workspace`, `gemini_workspace_config`, `gemini_git`,
  `gemini_start`, `gemini_shutdown`, `gemini_cancelled`, `gemini_process_exit`, `gemini_result`, `gemini_permissions`,
  `gemini_input`, `gemini_turn_limit`. All are additive values of existing fields.
- `Usage` and `RawMetadata` are `nil`; the `result` record's per-model token statistics are ignored until F3.10.
- Cancellation uses `internal/proctree`; descendants are in the group.

### Workspace configuration

A workspace holding a Gemini configuration path that could widen the settings, run commands, load extensions or redirect
the endpoint fails with `gemini_workspace_config` before the child starts and again after it ends (a file planted during the
run fails it; the Git guard keeps precedence, then this check, then the settings check). Until the spike the paths are
`.gemini/settings.json` (which also carries hooks), `.gemini/extensions`, `.gemini/commands`, `.gemini/policies`,
`.gemini/agents`, `.gemini/skills`, `.gemini/.env` and `.env` (the CLI is assumed to load `.env` files into its environment,
which could redirect the API endpoint). The CLI's env-file lookup is assumed to walk from the working directory up to `/`
and load the first `.gemini/.env` or `.env` it finds, so either file in any ancestor directory of the workspace is rejected
too; the message names the file, not the directory. A workspace below a home directory with a `~/.env` therefore cannot be
used until that file moves.

**Home-directory configuration (owner decision A, 2026-11-30).** The CLI always runs with a private `HOME`, so it does
not read the real user's home-level configuration through `HOME`. When the ancestor walk reaches the real user's home
directory (supplied by the composition root, `cmd/agentplane`, symlinks resolved), it skips that CLI's user-level
entries there, the entries the CLI reads from `$HOME`: `.gemini/.env`. Every other entry in the home directory (here
`.env`), every other ancestor, and the workspace root itself, even when it is the home directory, still fail closed. An
unknown home skips nothing. **Residual risk:** the skip is safe only if the CLI does not reach the real home by another
path (its own ancestor lookup, an absolute path, or a variable other than `HOME`); the spike must confirm this, and
otherwise a skipped file could steer the run. For this CLI the risk is concrete: the env-file lookup assumed above walks
up from the working directory and may itself load `<real home>/.gemini/.env` for a workspace under the home directory.
The walk compares symlink-resolved paths, so a symlinked workspace or bound cannot step past its boundary. `GEMINI.md` and other context files are untrusted context: the prompt says so and nothing is
trusted from them. Whether `security.folderTrust` changes what is loaded, and whether any other lookup walks up, are spike
items.

### Git control files

The invariant of ADR-0051 section 4 applies unchanged: the adapter runs the shared guard around the child, on every
outcome, and reports a change as `gemini_git`, ahead of the run's own failure. The guard reaches the adapter as
`agent.GitGuard` through `Workspaces.GitGuard`; this adapter does not copy or re-implement it.

### CLI contract

`agentplane run --adapter gemini --gemini-bin ABSOLUTE_PATH --redact-env GEMINI_API_KEY`, repeatable next to the other
adapters; ADR-0058 makes `--redact-env` mandatory for every set variable in `environment_refs`. `serve --gemini-bin` is
detection only. One row in `cmd/agentplane/adaptertable.go` yields the flags, validation, remedies and the capability row.
The graph schema is unchanged: `adapter: gemini` is a value of the existing field. No bundled graph template is added:
template rules S3 and S7 admit only Codex and Claude (ADR-0052) and would need their own ADR.

## Alternatives considered

- **Profile of the generic jsonl-cli adapter (#226) or ACP (`gemini --experimental-acp`, #224):** no place for the settings
  file, the denied-tool check, the workspace configuration rule or the result rebuild. Rejected (D1).
- **Antigravity CLI (`agy`):** closed source and browser OAuth on first run, which does not fit a private `HOME`. Rejected for
  v1 (D2); a separate adapter ID and its own spike if ever wanted.
- **Vertex AI authentication:** needs `GOOGLE_APPLICATION_CREDENTIALS` pointing outside the workspace; not needed for v1 (D3).
- **Shell allowed inside `--sandbox`:** Docker/Podman is absent on most machines and the sandbox varies by platform.
  Rejected for v1 (D4); a later amendment.
- **Waiting for schema-constrained output (D5):** blocks the adapter on the CLI; the strict final-message check is the same
  fail-closed contract.

## Consequences

### Positive

- Same neutral interface, event vocabulary, evidence model and cancellation semantics as the other adapters.
- The Git guard and the private directory are the shared implementations.
- Exit codes 42 and 53 are told apart from a general failure.

### Negative / trade-offs

- v1 agents cannot run commands; a Shell or test Gate node after the agent covers that in the graph.
- A repository that commits `.gemini/settings.json`, `.gemini/extensions` or a `.env` file, or that sits below a directory
  holding a `.env` (for example the user's home), cannot be used until the file is removed.
- An oversized `write_file` call or assistant chunk between tool calls fails the run with `gemini_permissions` (fail closed
  on a record that could have hidden a tool call).
- `git.go`, `gitguard.go`, `result.go`, `process.go` and `prompt.go` are near-copies of the Claude Code and Cursor files
  (a few lines differ: the adapter name and error prefix). Every fix there must be repeated in three packages until they
  move into `internal/agent/cliproc` or another shared package; that extraction is a follow-up, not part of F1.2c.
- Everything protocol-specific is an assumption until the spike; if the system settings do not have the assumed precedence a
  workspace could widen the tools, which only the `gemini_workspace_config` check, the Git guard and the denied-tool check
  partly catch.
- A model that writes text before the JSON object without a tool call in between fails the run (the chunks cannot be told
  apart from one message).
- Gemini CLI is being wound down for non-enterprise users; the adapter works with an API key only.

## Compatibility and migration

No graph, event schema or interface change. New CLI flags are opt-in; Codex, Claude Code, Cursor and Shell behavior is
unchanged. The `gemini` capability row changes from `detected_no_adapter` to `agent_adapter` only when configured, the
transition ADR-0025 anticipates.

## Validation

- Deterministic: fake CLI tests mapped in `docs/features/F1.2c-gemini-cli-adapter.md`.
- Pending spike: `docs/validation/F1.2c-gemini-cli-spike.md` (NOT RUN) closes the record shapes, the settings precedence, the
  tool names, the exit codes and the flag list.
- Pending real smoke: AC10 (`docs/validation/F1.2c-gemini-cli-smoke.md`, NOT RUN template). Without it F1.2c stays
  `in_progress` in the roadmap registry.
