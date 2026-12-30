# Installed Gemini CLI adapter guidance

The root `AGENTS.md` and parent `internal/agent/AGENTS.md` apply here.
This guide covers the installed Gemini CLI adapter (`gemini -p`, feature
F1.2c). Read the F1.2c spec, ADR-0054, ADR-0051 (especially section 4, the Git
guard policy), ADR-0010 (the Codex contract it mirrors) and F1.3/ADR-0011 before
changing process, result, Git or progress behavior. `internal/agent/claudecode`
and `internal/agent/cursor` are the references this package mirrors; the Gemini
differences are the system settings file, the result rebuilt from message chunks,
and the exit-code diagnostics.

**Unverified protocol.** The protocol was designed against the issue plan and the
public description of the headless mode, not a run of the real CLI (none was
available when this package was written). Every flag, record shape, file name and
variable name taken from the plan is marked `ASSUMED(spike)` in a doc comment.
Grep for that marker when the spike (`docs/validation/F1.2c-gemini-cli-spike.md`,
NOT RUN) runs and remove it only for details it confirmed. This adapter is for
the open-source Gemini CLI (`gemini`) with an API key; the Antigravity CLI (`agy`)
is a different product and out of scope (ADR-0054 D2).

## Find the owner

| Concern | Start here |
| --- | --- |
| Adapter, safe `Error`/diagnostic codes, execute flow, exit-code mapping | `adapter.go` |
| Detection data (version regex, required `--help` flags, remedy text) for the shared `cliproc.Detector` (absolute binary, platform gate, bounded probes in a private HOME, #273) | `detect.go` |
| argv, `environment_refs` and `secret_env`, private HOME and settings-path variables (the directory itself is `cliproc.NewPrivateDir`) | `env.go` |
| Private system settings file (tool allowlist/exclusion, MCP, telemetry), its post-run check, and the workspace configuration check (`gemini_workspace_config`) | `settings.go` |
| Stdin prompt: shared layout in `cliproc.BuildPrompt` plus the untrusted-context notice and `cliproc.FinalMessageInstruction` (#273) | `prompt.go` |
| Final message validation through `cliproc.ResultContract` with this adapter's messages (#273) | `result.go` |
| Bounded stream-json reader, projection to normalized events, final-message rebuild, denied-tool check | `progress.go` |
| `Workspaces`/`Observation` aliases of the shared `cliproc` Git evidence port (implemented over `internal/gitstate` in `cmd/tarmind/gitevidence.go`) and `evidence()`, which binds `cliproc.GitEvidence` to `gemini_*` errors | `git.go` |
| Git control-file guard (`gemini_git`): shared, lives in `internal/gitstate`; `cliproc.GitEvidence.Guard`/`Verify` map its failures through this package's `fail` | `internal/agent/cliproc/guard.go` |
| Process launch through `internal/agent/cliproc` and error mapping | `process.go` |

## Preserve these contracts

- Execution is an explicit CLI choice and an absolute binary. `Detect` checks an
  executable file, the `--version` response and the required flags in `--help`
  with 10 s bounded probes in a fresh private HOME; Darwin/Linux only, otherwise
  fail closed. A missing flag is `gemini_unsupported_capability`.
  `UsageReporting` is false; usage and raw metadata stay nil. A missing binary is
  "unavailable", not an error.
- argv is fixed (`arguments()`): `-p --output-format stream-json --approval-mode
  auto_edit --extensions none`. Never add `--yolo`, `-y`, `--approval-mode yolo`,
  a `--sandbox` override, `--allowed-mcp-server-names`, `--stream-partial-output`,
  `--model` or a key flag, and never put task text in argv. `TestArgvAndEnvironment`
  pins the whole argv. The task, advisory paths, context references and untrusted
  feedback go on stdin.
- The permission boundary is the private system settings file (`settings.go`),
  pointed to by `GEMINI_CLI_SYSTEM_SETTINGS_PATH` (assumed to have the highest
  precedence). It allows only file tools (`tools.core`), excludes Shell, the
  network tools and `save_memory` (`tools.exclude`), and switches MCP, telemetry,
  usage statistics and the updater off. Do not widen it as a fallback. The file is
  written 0400 and compared byte for byte after the run on every exit path; a
  difference is `gemini_permissions`. That is the only protection the adapter can
  add (the CLI's file tools are assumed to be confined to the workspace).
- Every tool name outside the settings allowlist (`allowedTools`) is denied, so
  the check fails closed on unknown, renamed, MCP or malformed names. A denied
  call counts as not run only for
  an explicit rejection (`status: error` with a rejection `error.type`). Any other
  `tool_result`, or a denied call with no result at the end of the stream, is
  `gemini_permissions` (and cancels the child on the first case). The permission
  failure wins over the exit status. A run with a valid result also fails with
  `gemini_permissions` when more oversized records were skipped before it than
  tool calls are still open: one could have hidden a denied `tool_use`.
- A workspace holding `.gemini/settings.json`, `.gemini/extensions`,
  `.gemini/commands`, `.gemini/policies`, `.gemini/agents`, `.gemini/skills`,
  `.gemini/.env` or `.env`, or an ancestor directory (up to `/`; every test bounds
  the walk with the unexported `configBoundary`, set to `tempRoot(t)`, and the walk
  compares symlink-resolved paths) holding `.gemini/.env` or `.env`, except the
  user-level `.gemini/.env` in the real user home (`Adapter.UserHome`, set by the
  composition root; skipped through `cliproc.UserHome`, owner decision A, ADR-0054),
  fails with `gemini_workspace_config` before the Git baseline and the child, and again after
  the run on every exit path (the Git guard keeps precedence, then this check, then
  the settings check). `GEMINI.md` and other context files are untrusted context,
  never configuration. The path list is provisional until the spike.
- The child environment is only `environment_refs` values, a granted
  `secret_env` value (ADR-0099) and the private `HOME` and
  `GEMINI_CLI_SYSTEM_SETTINGS_PATH`. Neither source may name those or
  `GEMINI_CLI_HOME` and `GEMINI_CLI_SYSTEM_DEFAULTS_PATH`. `AcceptsSecret` allows
  only `GEMINI_API_KEY`; a detection probe never gets it. Auth is
  `GEMINI_API_KEY` through `secret_env`, which is redacted automatically, or
  through `environment_refs`, which is not, so those runs pass
  `--redact-env GEMINI_API_KEY`. The private HOME is a fresh temp directory
  outside the workspace, removed after the run (a failed removal is always
  reported).
- Process tree, cancellation and cleanup are owned by `cliproc.Run` over
  `internal/proctree`. Stderr is discarded by `cliproc` and never surfaces.
- Diagnostic codes: `gemini_detection`, `gemini_unsupported_platform`,
  `gemini_unsupported_capability`, `gemini_environment`, `gemini_workspace`,
  `gemini_workspace_config`, `gemini_git`, `gemini_start`, `gemini_shutdown`,
  `gemini_cancelled`, `gemini_process_exit`, `gemini_result`, `gemini_permissions`,
  `gemini_input` (exit status 42), `gemini_turn_limit` (exit status 53). Never put
  raw stderr, API error text, tool content or task text in an error or event.
- The `result` record has no text. The final assistant message is rebuilt from the
  assistant `message` chunks after the last tool call (a `delta` chunk continues the
  open message; a complete message, a user message, `init` and every tool record end
  it) and must be exactly one JSON object `{summary, artifacts}` (checked with
  `cliproc.UniqueJSON`; no code fence, no prose before it). A missing, duplicate,
  oversized, damaged or error result, or a failure `status`, yields `gemini_result`
  and no accepted outputs. A failure `status` does not cancel the child, so its exit
  status (42, 53) still names the diagnostic. A record over 1 MiB is skipped without
  buffering; one skipped inside the final message spoils it; one after a valid result
  is rejected as ambiguous.
- Projection (`progress.go`) adds no event types: `init` -> `status
  session_started`; assistant text -> `text_delta`; `tool_use`/`tool_result` (by
  `tool_id`) -> `tool_call_started/finished`, or `file_changed` (`reported`,
  `write_file`/`replace` only, path confirmed inside the workspace), or
  `command_started/finished` (`run_shell_command`, no command text); `result` ->
  `status turn_completed`. A call that stays started is not a failure (except a
  denied one); a full table of 1024 pending calls fails closed. User messages (task
  echo), tool parameters and outputs, `error` and unknown records never cross this
  boundary.
- Evidence is Git-derived, as for Codex and Claude Code. A path the model reports
  is never evidence. The Git guard (`internal/gitstate`) is shared and handed over
  through `Workspaces.GitGuard`; it runs on every outcome and a change returns
  `gemini_git` ahead of the run's own failure. Do not copy or fork it.
- This package imports no other adapter (archtest R2,
  `TestGeminiAdapterIsIndependent`); shared code belongs in `cliproc` or
  `gitstate`.

## Choose regression tests

- Detection, argv/environment, settings file, workspace configuration, result
  boundaries, exit codes, Git evidence, private dir, feedback on stdin:
  `adapter_test.go`.
- Stream reader, projection, final-message rebuild, denied-tool failure, oversized
  records: `progress_test.go`.
- How the shared guard is used and reported as `gemini_git`: `gitguard_test.go`
  (the guard's internals: `internal/gitstate/guard_test.go`).
- Owned child cancellation and cleanup: `process_test.go` (the shared `adaptertest.CheckOwnedChildCleanup`). Probes in a private HOME:
  `detect_test.go`.

All tests use a fake POSIX shell CLI written inline; none uses the real CLI or an
API key. Run `go test ./internal/agent/gemini/...` and
`go test -race ./internal/agent/gemini/...` (Darwin/Linux for the process tests)
before `make check`. Update this guide when a named owner or contract changes.
