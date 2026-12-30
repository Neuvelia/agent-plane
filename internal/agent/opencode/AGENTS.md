# Installed OpenCode adapter guidance

The root `AGENTS.md` and parent `internal/agent/AGENTS.md` apply here.
This guide covers the installed OpenCode adapter (`opencode run`, feature F1.2g).
Read the F1.2g spec, ADR-0057, ADR-0051 (especially section 4, the Git guard
policy), ADR-0010 (the Codex contract it mirrors) and F1.3/ADR-0011 before
changing process, result, Git or progress behavior. `internal/agent/gemini` and
`internal/agent/cursor` are the references this package mirrors; the OpenCode
differences are the model flag, the private `OPENCODE_CONFIG` file over a CLI that
auto-approves by default, the ancestor-directory config check, the one-record tool
calls and the result taken from the last step's text.

**Unverified protocol.** The protocol was designed against the issue plan and the
public description of `opencode run`, not a run of the real CLI (none was
available when this package was written). Every flag, record shape, config key,
file name and variable name taken from the plan is marked `ASSUMED(spike)` in a
doc comment. Grep for that marker when the spike
(`docs/validation/F1.2g-opencode-spike.md`, NOT RUN) runs and remove it only for
details it confirmed. The owner accepted decisions D1-D4 = A of issue #266 on
2026-11-30 (ADR-0057 accepted); the protocol details stay pending the spike.

## Find the owner

| Concern | Start here |
| --- | --- |
| Adapter, safe `Error`/diagnostic codes, execute flow, failure precedence | `adapter.go` |
| Detection data (version regex, `run --help` probe and its required flags, remedy text) for the shared `cliproc.Detector` (#273) | `detect.go` |
| argv, `ValidateModel`, `environment_refs` and `secret_env`, reserved names, private HOME and fixed switches (the directory itself is `cliproc.NewPrivateDir`) | `env.go` |
| Private config file (permissions, disabled tools, MCP, plugins, sharing), its post-run check, and the workspace and ancestor configuration check (`opencode_config`) | `config.go` |
| Stdin prompt: shared layout in `cliproc.BuildPrompt` plus the untrusted-context notice and `cliproc.FinalMessageInstruction` (#273) | `prompt.go` |
| Final message validation through `cliproc.ResultContract` with this adapter's messages (#273) | `result.go` |
| Bounded JSON event reader, oversized-record classification, step/result tracking | `progress.go` |
| Tool record allowlist (denied or unknown tools fail closed) and projection | `tools.go` |
| `Workspaces`/`Observation` aliases of the shared `cliproc` Git evidence port (implemented over `internal/gitstate` in `cmd/tarmind/gitevidence.go`) and `evidence()`, which binds `cliproc.GitEvidence` to `opencode_*` errors | `git.go` |
| Git control-file guard (`opencode_git`): shared, lives in `internal/gitstate`; `cliproc.GitEvidence.Guard`/`Verify` map its failures through this package's `fail` | `internal/agent/cliproc/guard.go` |
| Process launch through `internal/agent/cliproc` and error mapping | `process.go` |

The Git evidence, guard, process, prompt and result helpers are shared in
`cliproc` (#273); `prompt.go` and `result.go` keep only the untrusted-context
notice and the result messages.

## Preserve these contracts

- Execution is an explicit CLI choice, an absolute binary and a PROVIDER/MODEL
  model (`--opencode-model`, ADR-0057 D2). `ValidateModel` is strict (lower-case
  provider, slash, model ID; no leading dash, no whitespace) and runs before the
  child starts (`opencode_model`). `Detect` needs no model; it checks an
  executable file, `--version` and the required flags of `run --help` (`--format`,
  `--model`) with 10 s bounded probes in a fresh private HOME; Darwin/Linux only.
  A missing flag is `opencode_unsupported_capability`. `UsageReporting` is false;
  usage and raw metadata stay nil.
- argv is fixed (`arguments()`): `run --format json --model PROVIDER/MODEL`. Never
  add `--dangerously-skip-permissions`, `--attach`, `--share`, `--port`, the
  `serve` subcommand, a positional message or a key flag, and never put task text
  in argv. `TestArgvAndEnvironment` pins the whole argv. The task, advisory paths,
  context references and untrusted feedback go on stdin.
- `opencode run` auto-approves every permission it is not told to deny, so the
  private config file pointed to by `OPENCODE_CONFIG` is the whole permission
  boundary: `permission` edit allow / bash deny / webfetch deny, the `bash`,
  `webfetch` and `task` tools disabled, `mcp` and `plugin` empty, `share`
  disabled, `autoupdate`, `formatter` and `lsp` off. Do not widen it as a
  fallback. It is written 0400 and compared byte for byte after the run on every
  exit path; a difference is `opencode_config`.
- A tool record names one completed call. A tool outside `allowedTools` (the file
  tools) counts as not run only with status `error`; any other status, including a
  call left pending or running, an unknown tool name or a record without a name,
  fails with `opencode_config` and cancels the child.
- A workspace holding `opencode.json`, `opencode.jsonc`, `.opencode` or `.env`, or
  any parent directory up to `/` holding `opencode.json`, `opencode.jsonc` or a
  `.opencode` with anything but the installer's `bin`, fails with
  `opencode_config` before the Git baseline and the child, and again after the run
  on every exit path. In the real user's home (`Adapter.UserHome`, injected by
  `cmd/tarmind`) the ancestor walk skips the user-level `.opencode`
  (`userLevelConfigFiles`, owner decision A, via `cliproc.UserHome`); the
  workspace root is always checked in full. Tests bound the walk at their
  symlink-resolved temp root (`configBoundary`, `tempRoot(t)`) (the Git guard keeps precedence, then this check, then the
  config file check). `AGENTS.md` and other instruction files are untrusted
  context. The path list is provisional until the spike.
- The child environment is only `environment_refs` values, granted `secret_env`
  values (ADR-0099), the private `HOME`, `OPENCODE_CONFIG` and the fixed
  `OPENCODE_DISABLE_*` switches. Neither source may name `HOME` or any
  `OPENCODE_*` or `XDG_*` variable (so `OPENCODE_PERMISSION` and
  `OPENCODE_CONFIG_CONTENT` never reach the child). `AcceptsSecret` allows only
  the key variable of the provider of `Model` (`loginkeys.go`: the derived
  `PROVIDER_API_KEY`, or the documented exception; none without a model,
  ADR-0099); a detection probe never gets it.
  The provider key comes through `secret_env`, which is redacted automatically,
  or through `environment_refs` (ADR-0057 D4), which is not, so those runs pass
  `--redact-env PROVIDER_KEY`, and `run` refuses to start without it when the key
  is set (ADR-0058). The private HOME is removed after the run (a failed removal
  is always reported).
- Process tree, cancellation and cleanup are owned by `cliproc.Run` over
  `internal/proctree`. Stderr is discarded by `cliproc` and never surfaces.
- Diagnostic codes: `opencode_detection`, `opencode_unsupported_platform`,
  `opencode_unsupported_capability`, `opencode_environment`, `opencode_workspace`,
  `opencode_git`, `opencode_start`, `opencode_shutdown`, `opencode_cancelled`,
  `opencode_process_exit`, `opencode_result`, `opencode_config`, `opencode_model`.
  Never put raw stderr, provider error text, tool content or task text in an error
  or event; of an `error` record only its `name` is read.
- There is no result record. The result is the text of the last finished step
  after its last tool call; a later text or tool record withdraws it. It must be
  exactly one JSON object `{summary, artifacts}` (`cliproc.UniqueJSON`; no code
  fence, no prose). A missing, oversized, damaged or unfinished result, an `error`
  record, or an unparseable stdout line yields `opencode_result` and no accepted
  outputs. A model `error` record (`ProviderModelNotFoundError`,
  `ProviderAuthError`) yields `opencode_model` unless the caller cancelled.
- A record over 1 MiB is skipped without buffering and classified from its first
  4 KiB: reasoning and step records are dropped, a text record spoils its step, a
  tool record whose name is an allowed tool is dropped, and anything else fails
  closed (`opencode_config` for a tool record, `opencode_result` otherwise).
- Projection adds no event types: the first `step_start` -> `status
  session_started`; text -> `text_delta`; an allowed tool -> `tool_call_started`
  and `tool_call_finished`, or `file_changed` (`reported`, `edit`/`write`/
  `multiedit` only, path confirmed inside the workspace); a rejected `bash` call ->
  `command_started/finished` (`failed`, no command text); a `step_finish` that sets
  the result -> `status turn_completed`. Reasoning, tool inputs and outputs, error
  records and unknown records never cross this boundary.
- Evidence is Git-derived. A path the model reports is never evidence. The Git
  guard (`internal/gitstate`) is shared and handed over through
  `Workspaces.GitGuard`; it runs on every outcome and a change returns
  `opencode_git` ahead of the run's own failure. Do not copy or fork it.
- This package imports no other adapter (archtest R2,
  `TestOpenCodeAdapterIsIndependent`).

## Choose regression tests

- Detection, argv/environment, model, result boundaries, process failures,
  denied tools, Git evidence, feedback on stdin: `adapter_test.go`.
- Private config file, workspace and ancestor configuration: `config_test.go`.
- Stream reader, projection, oversized records: `progress_test.go`.
- How the shared guard is used and reported as `opencode_git`: `guard_test.go`.
- Owned child cancellation and cleanup: `process_test.go` (the shared `adaptertest.CheckOwnedChildCleanup`). Probes in a private
  HOME: `detect_test.go`.

All tests use a fake POSIX shell CLI written inline; none uses the real CLI or a
provider key. Run `go test ./internal/agent/opencode/...` and
`go test -race ./internal/agent/opencode/...` (Darwin/Linux for the process tests)
before `make check`. Update this guide when a named owner or contract changes.
