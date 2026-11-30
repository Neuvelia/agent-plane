# ADR-0053 - Cursor CLI adapter: process permissions and evidence

**Status:** accepted, pending spike (2026-11-30). The owner decisions D1-D5 of issue #263 were taken as the recommended
options. The protocol assumptions below and the `stream-json` record shapes are **assumed** from the issue plan and
forum reports and have **not** been exercised against a running CLI. They are confirmed or changed by the spike in
`docs/validation/F1.2d-cursor-cli-spike.md` (NOT RUN); every change lands here as an amendment.
**Date:** 2026-11-30

## Context

ADR-0009 and ADR-0034 fix a provider-neutral Agent adapter interface. ADR-0010 fixes the process, permission and
evidence invariants for Codex; ADR-0051 maps them to Claude Code and, in section 4, makes the Git control-file guard an
invariant of every adapter whose agent can write files. F1.2d adds the installed Cursor CLI as the third adapter, reusing
the pieces extracted by #261: the private directory in `internal/agent/cliproc`, the shared guard in `internal/gitstate`
handed over through the adapter's `Workspaces` port, and the one-row adapter table.

Cursor differs from Claude Code on the trust boundary: print mode only proposes edits unless `--force` is passed, and
`--force` means "allow every tool call that is not denied", so the deny list in the CLI's permission file is the
boundary. Workspace-level configuration (`.cursor/cli.json`, `.cursor/mcp.json`, rules files) is read from the repository
the agent edits, and the stream has no result schema flag.

## Decision

### D1-D5 (accepted 2026-11-30)

| ID | Decision |
| --- | --- |
| D1 | A native adapter in `internal/agent/cursor`, not a profile of a generic adapter (#226, #224). The permission file and `--force` semantics need adapter-specific checks. |
| D2 | Adapter ID `cursor-agent`, equal to the existing capability row (ADR-0025); the binary path may point at `agent` or `cursor-agent`. Error-code prefix `cursor_` because the ID has a dash. |
| D3 | `--force` plus a private `cli-config.json` that allows only `Read(**)` and `Write(**)` and denies `Shell(*)` and every MCP tool. No Shell in v1. A denied tool whose completion is anything other than an explicit rejection is `cursor_permissions`. **Assumed, pending spike.** |
| D4 | A workspace holding a Cursor configuration file that could widen permissions or add MCP fails with `cursor_workspace_config` before the child starts. Until the spike, `.cursor/cli.json`, `.cursor/mcp.json` and `.cursor/hooks.json` are such files (checked before the child starts and again after it ends, so a file planted during the run fails it; the Git guard keeps precedence); rules files and `AGENTS.md` are untrusted context. **List pending spike.** |
| D5 | Authentication through `CURSOR_API_KEY` named in the node's `environment_refs`. Browser login needs the real `HOME` and is out of v1. |

### Invocation (assumed protocol)

```text
cursor-agent -p                  # prompt on stdin
  --output-format stream-json
  --force
  --trust                        # workspace trust, persisted only in the private HOME
  --sandbox enabled              # defence in depth even with Shell denied
```

`cmd.Dir` is the validated workspace. The task, advisory `allowed_paths`, `context_refs` and correction feedback go on
stdin as untrusted data, never in argv. The environment is exactly the named `environment_refs` values plus a private
`HOME` and `CURSOR_CONFIG_DIR` (`<HOME>/.cursor`). The adapter writes `<HOME>/.cursor/cli-config.json` before the child
starts:

```json
{"version":1,"permissions":{"allow":["Read(**)","Write(**)"],"deny":["Shell(*)","Mcp(*:*)","Write(.git/**)","Write(.cursor/**)","Write(<private HOME>/.cursor/**)"]}}
```

The three `Write` denials (the last one is the private config directory itself, so the agent cannot rewrite `cli-config.json` mid-run; ASSUMED) are defence in depth for the Git guard and for D4; the guard stays the real check. File name,
schema, rule syntax, the variable names and the semantics of every flag are assumptions to confirm.

### Codex-to-Cursor invariant mapping

| Codex invariant (ADR-0010) | Cursor CLI |
| --- | --- |
| `--ask-for-approval never` | print mode with `--force`; anything not denied runs without a prompt, so the deny list is the boundary |
| `--sandbox workspace-write` | no adapter-controlled OS sandbox; `--sandbox enabled` is defence in depth only (a forum report says headless it ignored `sandbox.json` on Linux); Shell and MCP denied in `cli-config.json`, so v1 agents have file tools only |
| `--ignore-user-config` | a private `HOME` and `CURSOR_CONFIG_DIR` with the adapter's own `cli-config.json`; workspace `.cursor/cli.json` and `.cursor/mcp.json` are rejected (D4) |
| `--ephemeral` | the private `HOME` is removed after the run, so no session, trust or credential cache survives |
| `--output-schema` + `--output-last-message` | no schema flag: the result is the final assistant message (the `result` string of the final `result` record), exactly one JSON object `{summary, artifacts}`, validated strictly |
| `--json` | `--output-format stream-json`; never `--stream-partial-output` (several undocumented assistant record forms) |
| `--no-daemon` | not applicable |
| never widen the sandbox | never `--yolo`, `--approve-mcps`, `--sandbox disabled` or `--api-key`; a test pins the whole argv |

Detection follows the other adapters: an absolute executable `Binary`, `--version` (a single dotted version token,
assumed) and `--help` probes for the required flags, 10 seconds each, in a fresh private `HOME` with the fixed adapter
environment and no `environment_refs`, Darwin and Linux only. A missing required flag fails closed
(`cursor_unsupported_capability`). No minimum version is enforced until the spike sets one. A script-based install
(`#!/usr/bin/env node`) cannot pass `Detect` because probes run without `PATH`.

### Result, progress and evidence

- Required result: the final assistant message, exactly one JSON object with a non-empty `summary` and `artifacts` whose
  `ref` values are non-empty, validated with the shared `UniqueJSON` (no code fence, no prose). The record must have
  `subtype: success` and no `is_error`. A missing, malformed, duplicated or oversized `result` record fails with
  `cursor_result` and accepts no outputs. Known quirk to confirm: the record is missing when a run fails; stderr stays
  redacted and out of events.
- Progress is a projection of `stream-json` onto the existing F1.3 event types: `system/init` to `status
  session_started`; `assistant` text blocks to `text_delta`; `tool_call` `started` and `completed` records (keyed by
  `call_id`, kind from `<kind>ToolCall`) to `tool_call_started/finished`, `file_changed` (`provenance: reported`, only
  for `write` and `edit` with a path confirmed inside the workspace) or `command_started/finished` (`shell`, no command
  text); `result` to `status turn_completed`. **No new event types and no event schema bump.** Reasoning, tool arguments
  and results, the task echo (`user` records), stderr, provider error text and task text are never projected. A call that
  stays `started` (the `completed` record can be lost after a reconnect) is not a failure. An oversized optional record is
  skipped without buffering; only an oversized or malformed `result` fails closed.
- A completed `shell` or `mcp` call whose result is not an explicit `rejected` (an `error` or `failure` may be a command
  that ran and failed) means a denied tool ran or the permission file was not honoured: `cursor_permissions`, cancelling
  the child. Other command-running tool kinds are not detected. A denied-kind `started` record can never be dropped silently: a duplicate `call_id`, a missing or overlong id, a full tracking table or a `completed` record of a denied kind without a usable id is `cursor_permissions` (a duplicate id of any other kind is `cursor_result`, ambiguous). A record skipped for size, or one without a usable id, marks the stream as having dropped a tool record; after that a `completed` record without a tracked start is `cursor_result`, and a denied call left unfinished at the end is `cursor_permissions`.
- Changed files come from the Git snapshot before and after, never from tool-reported paths.
- `node_evidence` records `adapter_id = "cursor-agent"`. New diagnostic codes: `cursor_detection`,
  `cursor_unsupported_platform`, `cursor_unsupported_capability`, `cursor_environment`, `cursor_workspace`,
  `cursor_workspace_config`, `cursor_git`, `cursor_start`, `cursor_shutdown`, `cursor_cancelled`, `cursor_process_exit`,
  `cursor_result`, `cursor_permissions`. All are additive values of existing fields.
- `Usage` and `RawMetadata` are `nil`; cost and tokens are deferred to F3.10.
- Cancellation uses `internal/proctree`; descendants are in the group.

### Git control files

The invariant of ADR-0051 section 4 applies unchanged: the adapter runs the shared guard around the child, on every
outcome, and reports a change as `cursor_git`, ahead of the run's own failure. The guard reaches the adapter as
`agent.GitGuard` through `Workspaces.GitGuard`; this adapter does not copy or re-implement it.

### CLI contract

`agentplane run --adapter cursor-agent --cursor-agent-bin ABSOLUTE_PATH`, repeatable next to the other adapters.
`serve --cursor-agent-bin` is detection only. One row in `cmd/agentplane/adaptertable.go` yields the flags, validation,
remedies and the capability row. The graph schema is unchanged: `adapter: cursor-agent` is a value of the existing field.
No bundled graph template is added: template rules S3 and S7 admit only Codex and Claude (ADR-0052) and would need their
own ADR.

## Alternatives considered

- **Profile of the generic jsonl-cli adapter (#226) or ACP (#224):** no place for the permission file, the deny-list
  check or the workspace configuration rule. Rejected (D1).
- **Shell allowed under `--sandbox enabled`:** depends on a sandbox a forum report says is ignored headless on Linux.
  Rejected for v1; a later amendment after the spike (D3 option B).
- **Accept workspace configuration as is:** lets the repository the agent edits widen its own permissions. Rejected (D4).
- **Browser login in the real `HOME`:** contradicts the private-`HOME` rule (D5).

## Consequences

### Positive

- Same neutral interface, event vocabulary, evidence model and cancellation semantics as Codex and Claude Code.
- The Git guard and the private directory are the shared implementations.

### Negative / trade-offs

- v1 agents cannot run commands; a Shell or test Gate node after the agent covers that in the graph.
- A repository that commits `.cursor/cli.json` or `.cursor/mcp.json` cannot be used until the file is removed.
- Everything protocol-specific is an assumption until the spike; a wrong deny-rule syntax would leave `--force`
  unrestricted, which only the Git guard and the `cursor_permissions` check partly catch.

## Compatibility and migration

No graph, event schema or interface change. New CLI flags are opt-in; Codex, Claude Code and Shell behavior is
unchanged. The `cursor-agent` capability row changes from `detected_no_adapter` to `agent_adapter` only when configured,
the transition ADR-0025 anticipates.

## Validation

- Deterministic: fake CLI tests mapped in `docs/features/F1.2d-cursor-cli-adapter.md`.
- Pending spike: `docs/validation/F1.2d-cursor-cli-spike.md` (NOT RUN) closes D3, D4, the record shapes and the flag list.
- Pending real smoke: AC10 (`docs/validation/F1.2d-cursor-cli-smoke.md`, NOT RUN template). Without it F1.2d stays
  `in_progress` in the roadmap registry.
