# Installed Cursor CLI adapter guidance

The root `AGENTS.md` and parent `internal/agent/AGENTS.md` apply here.
This guide covers the installed Cursor CLI adapter (`cursor-agent -p`, feature
F1.2d). Read the F1.2d spec, ADR-0053, ADR-0051 (especially section 4, the Git
guard policy), ADR-0010 (the Codex contract it mirrors) and F1.3/ADR-0011 before
changing process, result, Git or progress behavior. `internal/agent/claudecode`
is the reference this package mirrors.

**Unverified protocol.** The protocol was designed against the issue plan and
forum reports, not a run of the real CLI (none was available when this package
was written). Every flag, record shape, file name and variable name taken from
the plan is marked `ASSUMED(spike)` in a doc comment. Grep for that marker when
the spike (`docs/validation/F1.2d-cursor-cli-spike.md`, NOT RUN) runs and remove
it only for details it confirmed.

## Find the owner

| Concern | Start here |
| --- | --- |
| Adapter, safe `Error`/diagnostic codes, execute flow | `adapter.go` |
| Detection data (version regex, required `--help` flags, remedy text) for the shared `cliproc.Detector` (absolute binary, platform gate, bounded probes in a private HOME, #273) | `detect.go` |
| argv, `environment_refs` and `secret_env`, private HOME/config dir variables (the directory itself is `cliproc.NewPrivateDir`) | `env.go` |
| Private `cli-config.json` (allow/deny rules) and the workspace configuration check (`cursor_workspace_config`) | `permissions.go` |
| Stdin prompt: shared layout in `cliproc.BuildPrompt` plus the untrusted-context notice and `cliproc.FinalMessageInstruction` (#273) | `prompt.go` |
| Final message (`result` string) validation through `cliproc.ResultContract` with this adapter's messages (#273) | `result.go` |
| Bounded stream-json reader, projection to normalized events, denied-tool check | `progress.go` |
| `Workspaces`/`Observation` aliases of the shared `cliproc` Git evidence port (implemented over `internal/gitstate` in `cmd/tarmind/gitevidence.go`) and `evidence()`, which binds `cliproc.GitEvidence` to `cursor_*` errors | `git.go` |
| Git control-file guard (`cursor_git`): shared, lives in `internal/gitstate`; `cliproc.GitEvidence.Guard`/`Verify` map its failures through this package's `fail` | `internal/agent/cliproc/guard.go` |
| Process launch through `internal/agent/cliproc` and error mapping | `process.go` |

## Preserve these contracts

- Execution is an explicit CLI choice and an absolute binary (`cursor-agent` or
  `agent`). `Detect` checks an executable file, the `--version` response and the
  required flags in `--help` with 10 s bounded probes in a fresh private HOME;
  Darwin/Linux only, otherwise fail closed. A missing flag is
  `cursor_unsupported_capability`. `UsageReporting` is false; usage and raw
  metadata stay nil. A missing binary is "unavailable", not an error.
- argv is fixed (`arguments()`): `-p --output-format stream-json --force --trust
  --sandbox enabled`. Never add `--yolo`, `--approve-mcps`, `--sandbox disabled`,
  `--stream-partial-output` or `--api-key`, and never put task text in argv.
  `TestArgvAndEnvironment` pins the whole argv. The task, advisory paths, context
  references and untrusted feedback go on stdin.
- `--force` means "allow unless denied": the deny list in the private
  `cli-config.json` (`permissions.go`) is the whole permission boundary. Allow only
  `Read(**)` and `Write(**)`; deny `Shell(*)` and every MCP tool. Do not widen it
  as a fallback. Denied kinds are an allowlist (`allowedTools`: the expected file
  tools); `shell`, `mcp` and any unknown kind are denied. A denied completion other
  than an explicit `rejected` is `cursor_permissions` (the permission file was not
  honoured) and cancels the child; a denied call still started when the stream ends
  is `cursor_permissions` too. Never add a command-running kind to the allowlist.
  A denied-kind start record must never be dropped silently: duplicate, missing or
  overlong `call_id` is `cursor_permissions`; once a tool record was dropped (bad id,
  full table, oversized) an untracked completion is `cursor_result`.
- A workspace, or any ancestor directory of it up to `/`, holding `.cursor/cli.json`, `.cursor/mcp.json`, `.cursor/hooks.json`,
  `.cursor/sandbox.json`, `.claude/settings.json` or `.claude/settings.local.json` fails with
  `cursor_workspace_config` before the Git baseline and the child, and again when one appears during the run
  (the Git guard keeps precedence). In an ancestor that is the real user home
  (`Adapter.UserHome`, set by the composition root) the user-level
  `userLevelConfigFiles` (`.cursor/mcp.json`, `.cursor/hooks.json`,
  `.cursor/sandbox.json`, both `.claude` settings files) are skipped
  through `cliproc.UserHome` (owner decision A, ADR-0053); the workspace root is
  always checked in full. Rules files and
  `AGENTS.md` are untrusted context, never configuration. The file list is
  provisional until the spike.
- The child environment is only `environment_refs` values, a granted
  `secret_env` value (ADR-0101) and the private `HOME` and `CURSOR_CONFIG_DIR`.
  Neither source may name those. `AcceptsSecret` allows only `CURSOR_API_KEY`; a
  detection probe never gets it. Auth is `CURSOR_API_KEY` through `secret_env`,
  which is redacted automatically, or through `environment_refs`, which is not,
  so those runs pass `--redact-env CURSOR_API_KEY` (ADR-0058: `run` refuses a set
  ref it does not name). The private HOME is a fresh temp directory outside the
  workspace, removed after the run (a failed removal is always reported).
- Process tree, cancellation and cleanup are owned by `cliproc.Run` over
  `internal/proctree`. Stderr is discarded by `cliproc` and never surfaces.
- Diagnostic codes: `cursor_detection`, `cursor_unsupported_platform`,
  `cursor_unsupported_capability`, `cursor_environment`, `cursor_workspace`,
  `cursor_workspace_config`, `cursor_git`, `cursor_start`, `cursor_shutdown`,
  `cursor_cancelled`, `cursor_process_exit`, `cursor_result`, `cursor_permissions`.
  Never put raw stderr, API error text, tool content or task text in an error or
  event.
- The result is the `result` string of the final `result` record: exactly one JSON
  object `{summary, artifacts}` (checked with `cliproc.UniqueJSON`; no code fence).
  A missing (the CLI omits it when a run fails), duplicate, oversized, error or
  invalid record yields `cursor_result` and no accepted outputs. A record over
  1 MiB is skipped without buffering; an oversized record after a valid result is
  rejected as ambiguous.
- Projection (`progress.go`) adds no event types: `system/init` -> `status
  session_started`; assistant `text` blocks -> `text_delta`; `tool_call`
  started/completed (by `call_id`) -> `tool_call_started/finished`, or
  `file_changed` (`reported`, `write`/`edit` only, path confirmed inside the
  workspace), or `command_started/finished` (`shell`, no command text); `result` ->
  `status turn_completed`. An allowed call that stays `started` is not a failure. `user`
  records (task echo), tool arguments and results, reasoning and unknown records
  never cross this boundary.
- Evidence is Git-derived, as for Codex and Claude Code. A path the model reports
  is never evidence. The Git guard (`internal/gitstate`) is shared and handed over
  through `Workspaces.GitGuard`; it runs on every outcome and a change returns
  `cursor_git` ahead of the run's own failure. Do not copy or fork it.
- This package imports no other adapter (archtest R2,
  `TestCursorAdapterIsIndependent`); shared code belongs in `cliproc` or
  `gitstate`.

## Choose regression tests

- Detection, argv/environment, permission file, workspace configuration, result
  boundaries, Git evidence, private config dir, feedback on stdin: `adapter_test.go`.
- Stream reader, projection, denied-tool failure, oversized records: `progress_test.go`.
- Ancestor-directory workspace configuration: `permissions_test.go`.
- How the shared guard is used and reported as `cursor_git`: `gitguard_test.go`
  (the guard's internals: `internal/gitstate/guard_test.go`).
- Owned child cancellation and cleanup: `process_test.go` (the shared `adaptertest.CheckOwnedChildCleanup`). Probes in a private HOME:
  `detect_test.go`.

All tests use a fake POSIX shell CLI written inline; none uses the real CLI or an
API key. Run `go test ./internal/agent/cursor/...` and
`go test -race ./internal/agent/cursor/...` (Darwin/Linux for the process tests)
before `make check`. Update this guide when a named owner or contract changes.
