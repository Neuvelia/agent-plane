# ADR-0053 - Cursor CLI adapter: process permissions and evidence

**Status:** accepted, pending spike (2026-11-30). The repository owner accepted the recommended option A for every
owner decision D1-D5 on issue #263 on 2026-11-30. That acceptance covers the decisions, not the protocol: the protocol
details below (flags, permission file, rule syntax, tool kind names, `stream-json` record shapes) are **assumed** from
the issue plan and forum reports and have **not** been exercised against a running CLI. They stay pending until the
spike in `docs/validation/F1.2d-cursor-cli-spike.md` (NOT RUN) confirms or changes them; every change lands here as an
amendment.
**Date:** 2026-11-30

> Later: [ADR-0101](0101-secret-references-on-agent-nodes.md) (accepted 2026-12-31) also lets `secret_env` carry this login key.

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

### D1-D5 (owner accepted option A for each on #263, 2026-11-30)

| ID | Decision |
| --- | --- |
| D1 | A native adapter in `internal/agent/cursor`, not a profile of a generic adapter (#226, #224). The permission file and `--force` semantics need adapter-specific checks. |
| D2 | Adapter ID `cursor-agent`, equal to the existing capability row (ADR-0025); the binary path may point at `agent` or `cursor-agent`. Error-code prefix `cursor_` because the ID has a dash. |
| D3 | `--force` plus a private `cli-config.json` that allows only `Read(**)` and `Write(**)` and denies `Shell(*)` and every MCP tool. No Shell in v1. Denied-tool detection in the stream is an allowlist: every tool kind other than the expected file tools (`read`, `write`, `edit`, `delete`, `grep`, `glob`, `ls`; kind names ASSUMED) is treated as denied, so an unknown kind fails closed. A denied call that completes with anything other than an explicit rejection, or that starts and never completes, is `cursor_permissions`. **Open trust-boundary risk:** the patterns are written workspace-relative (`**`, no leading `/` or `~`) on the assumption that relative patterns resolve against the workspace; whether `Read(**)`/`Write(**)` also match paths outside the workspace (the real user's files, other repositories) is unknown. If they do, the agent can read and write outside the workspace and Git evidence does not see those writes. **Assumed, pending spike** (item 10). |
| D4 | A workspace holding a Cursor configuration file that could widen permissions or add MCP fails with `cursor_workspace_config` before the child starts. Until the spike, `.cursor/cli.json`, `.cursor/mcp.json` and `.cursor/hooks.json` are such files, looked for in the workspace root and in every ancestor directory up to `/` (the CLI may look upwards; ASSUMED). The check runs before the child starts and again after it ends, so a file planted during the run fails it; the Git guard keeps precedence. Rules files and `AGENTS.md` are untrusted context. **Open items:** `.cursor/environment.json` and `.cursor/` directories nested below the workspace root are not checked (a full tree walk on every run is not cheap in large repositories); a user-level file in the real home directory is skipped (owner decision A below). **List pending spike.** |
| D5 | Authentication through `CURSOR_API_KEY` named in the node's `environment_refs`. Browser login needs the real `HOME` and is out of v1. |

**Home-directory configuration (owner decision A, 2026-11-30).** The CLI always runs with a private `HOME`, so it does
not read the real user's home-level configuration through `HOME`. When the D4 ancestor walk reaches the real user's
home directory (supplied by the composition root, `cmd/agentplane`, symlinks resolved), it skips that CLI's user-level
entries there, the entries the CLI reads from `$HOME`: `.cursor/mcp.json` and `.cursor/hooks.json`. Every other entry in
the home directory (here `.cursor/cli.json`), every other ancestor, and the workspace root itself, even when it is the
home directory, still fail closed. An unknown home skips nothing. **Residual risk:** the skip is safe only if the CLI
does not reach the real home by another path (its own ancestor lookup, an absolute path, or a variable other than
`HOME`); the spike must confirm this, and otherwise a skipped file could steer the run.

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
(`cursor_unsupported_capability`). No minimum version is enforced until the spike sets one. Probes run without `PATH`,
so a script-based install whose interpreter is found through `PATH` (for example `#!/usr/bin/env node`) may fail
`Detect`; whether the shipped CLI is such a script is unknown (spike item 18).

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
- A denied kind is any tool kind outside the expected file tools (D3), including `shell`, `mcp` and kinds this adapter
  does not know. A completed denied call whose result is not an explicit `rejected` (an `error` or `failure` may be a
  command that ran and failed) means a denied tool ran or the permission file was not honoured: `cursor_permissions`,
  cancelling the child. A denied call that started and has no rejecting completion when the stream ends is
  `cursor_permissions` too, whether or not a record was dropped, even with a valid final result. A denied-kind `started` record can never be dropped silently: a duplicate `call_id`, a missing or overlong id, a full tracking table or a `completed` record of a denied kind without a usable id is `cursor_permissions` (a duplicate id of any other kind is `cursor_result`, ambiguous). A record skipped for size, or one without a usable id, marks the stream as having dropped a tool record; after that a `completed` record without a tracked start is `cursor_result`.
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

`agentplane run --adapter cursor-agent --cursor-agent-bin ABSOLUTE_PATH --redact-env CURSOR_API_KEY`, repeatable next
to the other adapters; ADR-0058 makes `--redact-env` mandatory for every set variable in `environment_refs`.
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
- Duplication with the Claude Code adapter: several files of `internal/agent/cursor` are near-copies of their
  `internal/agent/claudecode` counterparts (the Git evidence port and its test fake verbatim; the guard mapping, process
  launch, detection, result validation and their tests with small edits), and `cmd/agentplane/cursorworkspaces.go`
  embeds the Claude implementation of the port. Extracting the shared parts belongs to a follow-up issue, not to F1.2d.

## Compatibility and migration

No graph, event schema or interface change. New CLI flags are opt-in; Codex, Claude Code and Shell behavior is
unchanged. The `cursor-agent` capability row changes from `detected_no_adapter` to `agent_adapter` only when configured,
the transition ADR-0025 anticipates.

## Validation

- Deterministic: fake CLI tests mapped in `docs/features/F1.2d-cursor-cli-adapter.md`.
- Pending spike: `docs/validation/F1.2d-cursor-cli-spike.md` (NOT RUN) closes D3, D4, the record shapes and the flag list.
- Pending real smoke: AC10 (`docs/validation/F1.2d-cursor-cli-smoke.md`, NOT RUN template). Without it F1.2d stays
  `in_progress` in the roadmap registry.

## Amendment 2026-12-26: more files refuse the workspace

Implemented as recommended; owners may object in review.

D4's rule is that a repository does not configure the CLI. The list now also holds `.claude/settings.json` and
`.claude/settings.local.json`, whose hooks the CLI is documented to load as third-party hooks, and
`.cursor/sandbox.json`, which sets the sandbox the adapter asks for with `--sandbox enabled`. They are checked like
the others: workspace root and every ancestor, before the child starts and after it ends. In the real user home the
two Claude files and `.cursor/sandbox.json` are skipped (owner decision A): they are the user's own, not a
repository's. Still assumed, since no spike or
smoke ran: which of these files the CLI reads in print mode, and that the list is complete.
