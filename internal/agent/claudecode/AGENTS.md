# Installed Claude Code adapter guidance

The root `AGENTS.md` and parent `internal/agent/AGENTS.md` apply here.
This guide covers the installed Claude Code CLI adapter (`claude -p`, feature
F1.2b). Read the F1.2b plan/spec, ADR-0009/0010 (the Codex contract it mirrors)
and F1.3/ADR-0011 before changing process, result, Git or progress behavior.

**Unverified protocol.** The protocol was designed against the plan, not a
run of the real CLI (none was available when this package was written). Every
flag, record shape and variable name taken from the plan is marked
`ASSUMED(spike)` in a doc comment. Grep for that marker when the spike
(plan step 0) runs and remove it only for details it confirmed.

## Find the owner

| Concern | Start here |
| --- | --- |
| Adapter, safe `Error`/diagnostic codes, execute flow | `adapter.go` |
| Detection data (version regex, required `--help` flags, remedy text) for the shared `cliproc.Detector` (absolute binary, platform gate, bounded probes in a private HOME, #273) | `detect.go` |
| argv, `environment_refs` and `secret_env`, fixed adapter env, private HOME/config dir variables (the directory itself is `cliproc.NewPrivateDir`) | `env.go` |
| Stdin prompt: shared layout in `cliproc.BuildPrompt`, no trailer (#273) | `prompt.go` |
| Final `structured_output` validation through `cliproc.ResultContract` with this adapter's messages (#273) | `result.go` |
| Bounded stream-json reader and projection to normalized events | `progress.go` |
| `Workspaces`/`Observation` aliases of the shared `cliproc` Git evidence port (implemented over `internal/gitstate` in `cmd/tarmind/gitevidence.go`) and `evidence()`, which binds `cliproc.GitEvidence` to `claude_*` errors | `git.go` |
| Git control-file guard (`claude_git`): the guard is shared and lives in `internal/gitstate/guard.go` and `guardprint.go` (what is hashed); `cliproc.GitEvidence.Guard`/`Verify` map its failures through this package's `fail` | `internal/agent/cliproc/guard.go` |
| Process launch through `internal/agent/cliproc` and error mapping | `process.go` |
| Account-token mode guard: blank token, workspace project settings (ADR-0081 D6) | `settingsguard.go` |

## Preserve these contracts

- Execution is an explicit CLI choice and an absolute binary. `Detect` checks
  an executable file, the `--version` response and the required flags in
  `--help` with 10 s bounded probes in a fresh private HOME with only the fixed adapter environment; Darwin/Linux
  only, otherwise fail closed. `UsageReporting` is false; usage and raw
  metadata stay nil (plan D9). Missing binary is "unavailable", not an error.
- argv is fixed per authentication mode (`arguments(mode)`): stream-json with `--verbose`, `--json-schema`,
  `--no-session-persistence`, `acceptEdits` with `--permission-prompts none`,
  `--tools Read,Edit,Write,Glob,Grep`, `--strict-mcp-config`,
  `--disable-slash-commands`, then `--bare` (API-key mode) or
  `--setting-sources ""` (account-token mode, ADR-0081). Bash is NOT enabled (plan D4 fallback a:
  Claude Code has no OS sandbox by default, so it is weaker than Codex
  `workspace-write`; file tools only until a sandbox is confirmed). Never add
  `bypassPermissions`, `--dangerously-skip-permissions`,
  `--allow-dangerously-skip-permissions` or `--bg`, and never widen `--tools`
  as a fallback. `TestArgvAndEnvironment` pins this. The task, advisory paths,
  context references and untrusted feedback go on stdin, never argv.
- The child environment is only `environment_refs` values, granted `secret_env`
  values (ADR-0099) and fixed adapter constants (telemetry/updater switches,
  private `HOME`, `CLAUDE_CONFIG_DIR`); `cliproc.Environment` builds the first
  two. Neither may name an adapter-owned variable. `AcceptsSecret` allows only
  the two login names, and the rules below read the delivered value whichever
  field named it. A detection probe never gets a secret. Auth is `ANTHROPIC_API_KEY`
  (plan D6) or a Claude account token `CLAUDE_CODE_OAUTH_TOKEN` from
  `claude setup-token` (ADR-0081) through `environment_refs` or `secret_env`; naming the token
  selects account-token mode (`authModeFor`), which drops `--bare` (it never
  reads OAuth) for `--setting-sources ""` and adds
  `CLAUDE_CODE_DISABLE_CLAUDE_MDS=1`; naming both is `claude_environment`.
  Until the spike verifies `--setting-sources ""`, account-token mode also
  refuses (`claude_environment`, before the child starts, on every Execute and
  so every attempt) a blank token and a workspace whose `.claude` is a symlink
  or holds any entry named `settings.json`/`settings.local.json`
  (`settingsguard.go`, ADR-0081 D6). API-key mode has no such guard.
  `run` refuses unless `--redact-env` names every set ref (ADR-0058,
  `cmd/tarmind/agentenv.go`). The private HOME rules out the person's own
  `/login` sign-in and keychain files. The private HOME is a fresh temp
  directory verified to be outside the workspace and removed after the run, so
  CLI config writes cannot reach the workspace or Git evidence (plan D5).
  `cmd.Dir` is the canonical workspace (no `--cd` equivalent exists).
- Process tree, cancellation and cleanup are owned by `cliproc.Run` over
  `internal/proctree`; `claude_cancelled` when the tree was emptied,
  `claude_shutdown` when it could not be. Stderr is discarded by `cliproc`.
- Diagnostic codes: `claude_detection`, `claude_unsupported_platform`,
  `claude_unsupported_capability`, `claude_environment`, `claude_workspace`,
  `claude_git`, `claude_start`, `claude_shutdown`, `claude_cancelled`,
  `claude_process_exit`, `claude_result`, `claude_progress`. Never put raw
  stderr, API error text, tool content or task text in an error or event.
- Stream records are private. A record larger than 1 MiB is skipped without
  being buffered (unlike Codex, where size fails closed), because tool
  results can be large. A skipped record can never be the result, so an
  oversized, missing, duplicate, invalid or error `result` yields
  `claude_result` and no accepted outputs; an oversized record after a valid
  result is rejected as ambiguous. Invalid, duplicate-key or unknown optional
  records are skipped. A successful result needs `subtype: success`,
  no `is_error`, and `structured_output` with exactly `summary` (nonempty)
  and `artifacts` (nonempty `ref`, optional `name`), checked with
  `cliproc.UniqueJSON`.
- Projection (`progress.go`) adds no event types: `system/init` ->
  `status session_started`; completed assistant `text` block -> `text_delta`
  (not token streaming); `thinking` skipped; `Bash` tool_use/result ->
  `command_started/finished` (no command text, exit code nil); `Edit`/`Write`/
  `MultiEdit`/`NotebookEdit` + successful result -> `file_changed` with
  `reported` provenance only when the path is confirmed inside the workspace
  (action is always `update`); other tools -> `tool_call_started/finished`
  (name and status only); `result` -> `status turn_completed`. Tool inputs,
  tool results, thinking and unknown records never cross this boundary.
- Evidence is Git-derived, as for Codex: snapshot before, snapshot after a
  valid result, sorted unique `observed` paths via the `Workspaces` port (backed by `internal/gitstate` in the composition root, which also builds the Git guard behind `Workspaces.GitGuard`; this package imports no other adapter). A path
  the model reports is never evidence. Initially ignored content is not
  hashed; newly exposing an ignored path fails closed (`claude_git`).
- Git's own files are fingerprinted before the child starts and verified
  after it ends on **every** path (success, nonzero exit, cancellation, bad
  result); a change returns `claude_git` and wins over the run's own failure.
  Do not go back to a list of dangerous files: redirection (`commondir`, the
  `gitdir:` file) bypassed that twice. Guarded (ADR-0051 §4): the workspace's
  `.git` entry; every file of each Git directory, following symlinked
  directories, except what `internal/gitstate/guardprint.go` skips (data directories directly
  under a Git directory, transient index/state files at any depth and, in a
  linked worktree, the main checkout's own state in the shared directory
  except its `config.worktree` and rebase/sequencer todo lists),
  with `objects/info/alternates` kept; other worktrees' `commondir`, `gitdir`
  and `config.worktree` (worktrees being added or removed are ignored); hooks
  directories, files and program paths named in the local config
  (`gitstate.GitControlPaths`). Symlinks are checked through to a
  regular-file target; a file that vanishes mid-read counts as absent.
  `verify` also resolves the locations again and keeps the process-termination
  record. Over 10 000 files or 64 MiB fails closed. Only add to the skip lists
  Git data that ordinary commands rewrite and that names no code Git runs; a false
  failure there is better than a bypass.
- `text_delta` is forwarded whole; the runtime redacts and splits it into
  bounded events. Other payloads are validated before they are emitted.
- The stdin prompt lists advisory paths and context references as JSON arrays.

## Choose regression tests

- Detection, argv/environment, result boundaries, Git evidence, private
  config dir, feedback on stdin: `adapter_test.go`.
- Stream reader, projection, oversized-record handling: `progress_test.go`.
- Git control-file guard through this adapter: `gitguard_test.go`; the guard's bypass and acceptance cases: `internal/gitstate/guard_bypass_test.go` (internals: `guard_test.go`).
- Owned child cancellation and ordinary-exit cleanup: `process_test.go` (the shared `adaptertest.CheckOwnedChildCleanup`).
- Shared snapshot behavior: `internal/gitstate`; process helpers:
  `internal/agent/cliproc`.

All tests use a fake POSIX shell CLI; none uses the real `claude` or an API
key. Run `go test ./internal/agent/claudecode/...` and
`go test -race ./internal/agent/claudecode/...` (Darwin/Linux for the process
tests) before `make check`. Update this guide when a named owner or contract
changes.
