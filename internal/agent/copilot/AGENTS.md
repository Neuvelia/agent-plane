# Installed GitHub Copilot CLI adapter guidance

The root `AGENTS.md` and parent `internal/agent/AGENTS.md` apply here.
This guide covers the installed GitHub Copilot CLI adapter (`copilot -p`,
feature F1.2f). Read the F1.2f spec, ADR-0056, ADR-0051 (especially section 4,
the Git guard policy), ADR-0010 (the Codex contract it mirrors) and
F1.3/ADR-0011 before changing process, result, Git or progress behavior.
`internal/agent/gemini` is the closest reference; the Copilot differences are
that the permission boundary is argv (allow/deny rules, built-in MCP off), the
JSONL record shapes, the allowlist of tool kinds, and the ancestor walk of the
workspace configuration check.

**Unverified protocol.** The protocol was designed against the issue plan and
the public description of the CLI and the Copilot SDK session events, not a run
of the real CLI (none was available when this package was written). Every flag,
record shape, tool name and variable name taken from the plan is marked
`ASSUMED(spike)` in a doc comment. Grep for that marker when the spike
(`docs/validation/F1.2f-copilot-cli-spike.md`, NOT RUN) runs and remove it only
for details it confirmed. The owner decisions D1-D4 of issue #265 are assumed to
be the recommended options (A) until the owner confirms them (ADR-0056).

## Find the owner

| Concern | Start here |
| --- | --- |
| Adapter, safe `Error`/diagnostic codes, execute flow | `adapter.go` |
| Detection data (first-line version regex, required `--help` flags with the MCP switch checked first under its own message, D3, remedy text) for the shared `cliproc.Detector` (#273) | `detect.go` |
| argv, `environment_refs` and `secret_env`, reserved names, private HOME and XDG variables (the directory itself is `cliproc.NewPrivateDir`) | `env.go` |
| Workspace and ancestor configuration check (`copilot_workspace_config`) | `workspaceconfig.go` |
| Stdin prompt: shared layout in `cliproc.BuildPrompt` plus the untrusted-context notice and `cliproc.FinalMessageInstruction` (#273) | `prompt.go` |
| Final message validation through `cliproc.ResultContract` with this adapter's messages (#273) | `result.go` |
| Bounded JSONL reader, final message, terminal record, skipped-record rules | `progress.go` |
| Tool allowlist, tool-call tracking, projection, denied-tool check | `tools.go` |
| `Workspaces`/`Observation` aliases of the shared `cliproc` Git evidence port (implemented over `internal/gitstate` in `cmd/tarmind/gitevidence.go`) and `evidence()`, which binds `cliproc.GitEvidence` to `copilot_*` errors | `git.go` |
| Git control-file guard (`copilot_git`): shared, lives in `internal/gitstate`; `cliproc.GitEvidence.Guard`/`Verify` map its failures through this package's `fail` | `internal/agent/cliproc/guard.go` |
| Process launch through `internal/agent/cliproc` and error mapping | `process.go` |

## Preserve these contracts

- Execution is an explicit CLI choice and an absolute binary. `Detect` checks an
  executable file, the first line of `--version` and the required flags in
  `--help` with 10 s bounded probes in a fresh private HOME; Darwin/Linux only.
  Only a bare version token is accepted: the sentence the real CLI prints stays
  refused until the open points are decided (ADR-0056, amendment 2026-12-29).
  A missing flag is `copilot_unsupported_capability`; a missing
  `--disable-builtin-mcps` has its own message (D3: no switch, no run).
  `UsageReporting` is false; usage and raw metadata stay nil.
- argv is fixed (`arguments()`): `-p - --output-format json --allow-tool write
  --deny-tool shell --deny-tool github-mcp-server --disable-builtin-mcps
  --disallow-temp-dir --no-auto-update`. Never add `--allow-all-tools`,
  `--allow-all-paths`, `--allow-all`, `--yolo`, an `--allow-tool 'shell...'`
  rule, `--allow-all-urls`, `--allow-url`, `--add-dir`, an MCP enable flag,
  `--agent`, `--model`, `--resume` or `--continue`, and never put task text in
  argv. `TestArgvAndEnvironment` pins the whole argv.
- The child environment is only `environment_refs` values, a granted
  `secret_env` value (ADR-0101) and the private `HOME`, `XDG_CONFIG_HOME` and
  `XDG_STATE_HOME`. Neither source may name those, `COPILOT_HOME` or
  `COPILOT_ALLOW_ALL` (the environment form of `--allow-all-tools`).
  `AcceptsSecret` allows only `COPILOT_GITHUB_TOKEN` and `GH_TOKEN`; with a token
  from `secret_env`, naming both in any field is `copilot_environment`. A
  detection probe never gets a token. Auth is one of them through `secret_env`,
  which is redacted automatically, or through `environment_refs` (D2), which is
  not, so those runs pass `--redact-env COPILOT_GITHUB_TOKEN`; `run` refuses to
  start without it while the variable is set (ADR-0058).
- Tool kinds are an allowlist (`allowedTools`): file tools and bookkeeping tools.
  Every other kind (shell, web fetch, MCP, an unknown tool) is denied and counts
  as not run only for an explicit rejection (`success: false` with a rejection
  `error.code`). Any other completion, a denied call still pending at the end of
  the stream, an untrackable denied start, or a skipped record that may have
  started a tool call is `copilot_permissions`. The permission failure wins over
  the exit status.
- A workspace holding `.github/agents`, `.claude/agents`, `.github/hooks`, `.copilot`, `.mcp.json`
  `.vscode/mcp.json`, `.github/mcp.json`, `.github/copilot/settings.json`,
  `.github/copilot/settings.local.json`, `.claude/settings.json` or
  `.claude/settings.local.json`, or an ancestor directory holding one of these, fails with `copilot_workspace_config` before the Git baseline and
  the child, and again after the run on every exit path (the Git guard keeps
  precedence). The exceptions are `.copilot`, `.claude/settings.json` and `.claude/settings.local.json` in the real user home
  (`Adapter.UserHome`, from the composition root): the ancestor walk skips the
  `userLevelConfigFiles` there through `cliproc.UserHome.SkipsAncestorEntry`
  (owner decision A, ADR-0056); `.claude/agents` is still checked there; the workspace root is always checked in full.
  Tests bound the walk with `configBoundary: tempRoot(t)`. Instruction files are
  untrusted context, never configuration.
- The result is the last `assistant.message` after the last tool record; it must
  be exactly one JSON object `{summary, artifacts}`. `session.idle` is the
  terminal record; `session.error` marks failure without cancelling the child.
  A missing, duplicate, oversized, spoiled or invalid result yields
  `copilot_result` and no accepted outputs. Only `assistant.usage` and
  `session.shutdown` may follow the terminal record.
- Projection adds no event types: `session.start` -> `status session_started`;
  assistant text -> `text_delta`; tool records -> `tool_call_started/finished`,
  `file_changed` (`reported`, `create`/`edit` with a confirmed path) or
  `command_started/finished` (`bash`/`powershell`, no command text);
  `session.idle` -> `status turn_completed`. Reasoning, deltas, tool arguments
  and results, the task echo, usage, error text and stderr never cross it.
- Evidence is Git-derived. The Git guard is shared (`internal/gitstate`) and
  handed over through `Workspaces.GitGuard`; a change returns `copilot_git`
  ahead of the run's own failure.
- This package imports no other adapter (`TestCopilotAdapterIsIndependent`).
  The Git evidence, guard, process, detection, prompt and result helpers are
  shared in `cliproc` (#273); this package keeps only its provider-specific data.

## Choose regression tests

- Detection, argv/environment, workspace configuration, result boundaries, Git
  evidence, private dir, feedback on stdin: `adapter_test.go`.
- Stream reader, projection, allowlist, skipped records: `progress_test.go`.
- How the shared guard is used and reported: `gitguard_test.go`.
- Owned child cancellation: `process_test.go` (the shared `adaptertest.CheckOwnedChildCleanup`). Probes in a private HOME:
  `detect_test.go`.

All tests use a fake POSIX shell CLI written inline; none uses the real CLI or a
token. Run `go test -race ./internal/agent/copilot/...` before `make check`.
