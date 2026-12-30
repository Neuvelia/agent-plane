# Installed Grok Build adapter guidance

The root `AGENTS.md` and parent `internal/agent/AGENTS.md` apply here.
This guide covers the installed Grok Build CLI adapter (xAI, `grok -p`, feature
F1.2e). Read the F1.2e spec, ADR-0055, ADR-0051 (especially section 4, the Git
guard policy), ADR-0010 (the Codex contract it mirrors) and F1.3/ADR-0011 before
changing process, result, Git or progress behavior. `internal/agent/claudecode`
is the reference this package mirrors (the record shapes are assumed to be
Claude Code's); the Grok differences are the `--sandbox` and `--no-telemetry`
flags, a tool allowlist instead of a denylist, and the workspace and ancestor
configuration check.

**Unverified protocol.** The owner accepted decisions D1-D4 = A of issue #264
on 2026-11-30 (ADR-0055 accepted). The protocol comes from
the issue plan and third-party guides, not a run of the real CLI. Every assumed
flag, record shape, file name and variable name is marked `ASSUMED(spike)` in a
doc comment. Grep for that marker when the spike
(`docs/validation/F1.2e-grok-build-spike.md`, NOT RUN) runs and remove it only
for details it confirmed.

## Find the owner

| Concern | Start here |
| --- | --- |
| Adapter, safe `Error`/diagnostic codes, execute flow, exit mapping | `adapter.go` |
| Detection data (version regex, required `--help` flags incl. `--no-telemetry`, remedy text) for the shared `cliproc.Detector` (#273) | `detect.go` |
| argv, tool allowlist, `environment_refs` and `secret_env`, private HOME | `env.go` |
| Workspace and ancestor configuration check (`grok_workspace_config`) | `workspaceconfig.go` |
| Stdin prompt: shared layout in `cliproc.BuildPrompt` plus the untrusted-context notice (#273) | `prompt.go` |
| Structured output validation through `cliproc.ResultContract` with this adapter's messages (#273) | `result.go` |
| Bounded stream-json reader, projection, allowlist and skipped-record checks | `progress.go` |
| `Workspaces`/`Observation` aliases of the shared `cliproc` Git evidence port (implemented over `internal/gitstate` in `cmd/tarmind/gitevidence.go`) and `evidence()`, which binds `cliproc.GitEvidence` to `grok_*` errors | `git.go` |
| Git control-file guard (`grok_git`): shared, lives in `internal/gitstate`; `cliproc.GitEvidence.Guard`/`Verify` map its failures through this package's `fail` | `internal/agent/cliproc/guard.go` |
| Process launch through `internal/agent/cliproc` and error mapping | `process.go` |

## Preserve these contracts

- Execution is an explicit CLI choice and an absolute binary. `Detect` checks an
  executable file, the `--version` response and the required flags in `--help`
  with 10 s bounded probes in a fresh private HOME; Darwin/Linux only. A missing
  flag, including `--no-telemetry` (D4), is `grok_unsupported_capability`.
- argv is fixed (`arguments()`): `-p --output-format stream-json --json-schema
  <schema> --permission-mode dontAsk --sandbox workspace --max-turns 50 --tools
  Read,Edit,Write,Glob,Grep --no-telemetry`. Never add `--permission-mode
  bypassPermissions`, `--permission-mode auto`, `--sandbox off`, any
  `--dangerously-*` flag, a model or key flag, or task text. `TestArgvAndEnvironment`
  pins the whole argv.
- A `tool_use` of a tool outside `allowedTools` (any name, also unreadable or
  missing) is `grok_permissions` at once and cancels the child; no completion is
  needed. A skipped record other than an oversized `user` record may hide a tool
  call: an unmatched `tool_result` fails at once, and a run that otherwise
  succeeded fails at the end with `grok_permissions`.
- A `.grok`, `.env`, `.mcp.json`, `.claude/settings.json`,
  `.claude/settings.local.json`, `.cursor/hooks.json` or `.cursor/mcp.json`
  entry in the workspace or any ancestor up to `/` is
  `grok_workspace_config`, before the Git baseline and again after the run (the
  Git guard keeps precedence). Only the ancestor loop skips the user-level
  `userLevelConfigFiles` (`.grok`, `.claude/settings.json`, `.claude/settings.local.json`,
  `.cursor/hooks.json`, `.cursor/mcp.json`) in the real home (`Adapter.UserHome`, from
  `realUserHome()` in the composition root; `cliproc.UserHome`), owner decision
  A; the workspace root is checked in full. Tests bound the walk with the
  unexported `configBoundary`, set to `tempRoot(t)`, and the walk compares
  symlink-resolved paths, so stray host files above the temp root are ignored. `GROK.md` and other context files are untrusted
  context, never configuration.
- The child environment is only `environment_refs` values, a granted
  `secret_env` value (ADR-0099), the private `HOME` and the
  `compatibilitySwitches` set to `false` (vendor-documented Claude/Cursor
  scanners). Neither source may name `HOME`, `GROK_HOME`, `GROK_CONFIG_DIR` or a
  switch. `AcceptsSecret` allows only `XAI_API_KEY`; a detection probe never gets
  it. Auth is `XAI_API_KEY` through `secret_env`, which is redacted
  automatically, or through `environment_refs`, where runs pass
  `--redact-env XAI_API_KEY` (ADR-0058 makes `run` refuse it otherwise).
- The result is the `structured_output` of the single success `result` record,
  exactly `{summary, artifacts}` (`cliproc.UniqueJSON`). Failure subtypes are
  `grok_result`, `error_max_turns` is `grok_turn_limit`; any nonzero exit
  (including the inactivity timeout) is `grok_process_exit`. Usage and raw
  metadata stay nil. Any record after a valid result is rejected.
- Projection adds no event types: `system/init` -> `status session_started`;
  text blocks -> `text_delta`; `Read`/`Glob`/`Grep` -> `tool_call_*`;
  `Edit`/`Write` -> `file_changed` (`reported`, confirmed path, successful
  result only); result -> `status turn_completed`. Thinking, tool inputs and
  outputs, the task echo, stderr and provider text never cross this boundary.
- Evidence is Git-derived. The Git guard is shared and handed over through
  `Workspaces.GitGuard`; do not copy or fork it.
- This package imports no other adapter (`TestGrokAdapterIsIndependent`).
  The Git evidence, guard, process, detection, prompt and result helpers are
  shared in `cliproc` (#273); this package keeps only its provider-specific data.

## Choose regression tests

- Detection, argv/environment, workspace configuration, result boundaries, exit
  mapping, Git evidence, private dir, feedback on stdin: `adapter_test.go`.
- Stream reader, projection, allowlist and skipped-record failures:
  `progress_test.go`.
- Shared guard usage reported as `grok_git`: `guard_test.go`.
- Owned child cancellation: `process_test.go` (the shared `adaptertest.CheckOwnedChildCleanup`). Probes in a private HOME:
  `detect_test.go`.

All tests use a fake POSIX shell CLI written inline; none uses the real CLI or an
API key. Run `go test -race ./internal/agent/grok/...` before `make check`.
