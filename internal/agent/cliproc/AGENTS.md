# CLI process helpers guidance

The root `AGENTS.md` and parent `internal/agent/AGENTS.md` apply here. This
package holds provider-neutral helpers shared by CLI-backed adapters
(`codex`, `claudecode`, `cursor`, `gemini`, `grok`, `copilot` and `opencode`). It imports only the standard library, `internal/proctree`
and the neutral contract `internal/agent` (which must never import it back),
`internal/domain/secrets` (the granted values),
never a concrete provider or `internal/gitstate`, so every adapter can use it
without importing another adapter (R2).

## Find the owner

| Concern | Start here |
| --- | --- |
| Child launch in an owned process tree (process group on Darwin/Linux, Job Object on Windows), cancellation and failure classification | `process_owned.go` |
| Fail-closed behavior on platforms other than Darwin, Linux and Windows | `process_other.go` |
| `Spec`, `Stage`, classified `Error` | `run.go` |
| `RunDiagnosed`: run and map a classified failure through the adapter's `fail` with its termination record (#273) | `diagnose.go` |
| The graph-decided child variables: `environment_refs` read from the runner, then the granted `secret_env` values; reserved names, reserved prefixes and repeated names are refused (`Environment`, `Value`, ADR-0099; used by every CLI adapter except `codex`) | `environment.go` |
| Private HOME/config directory (create 0700 outside the workspace, remove, `DirVars`) | `privatedir.go` |
| Bounded capture buffer | `buffer.go` |
| Real user home and the CLI's user-level entries skipped there by a workspace-configuration ancestor walk (owner decision A) | `userhome.go` |
| Duplicate-key, UTF-8 and JSON-depth check | `json.go` |
| Shared Git evidence port (`Workspaces`, `Observation`), `GitEvidence` (canonical workspace, baseline, observed changes) and `WorkspaceRelative` for reported paths (#273) | `evidence.go` |
| Git control-file guard handling: fail closed on a nil guard, map guard failures to the adapter's git code (ADR-0051 §4) | `guard.go` |
| Stdin prompt layout (`BuildPrompt`: task, untrusted feedback, advisory scope, context refs, adapter trailer) and `FinalMessageInstruction` (#273) | `prompt.go` |
| `{summary, artifacts}` result validation (`ResultContract`) with the adapter's envelope messages (#273) | `result.go` |
| `WithTermination`: copy the run's termination record onto a later failure (#273) | `termination.go` |
| `Detector`: capability detection of a CLI adapter (absolute executable binary, Darwin/Linux gate, 10 s `--version` and help probes in a private HOME, ordered fail-closed `FlagCheck`s, remedy text) (#273) | `detect.go` |

## Preserve these contracts

- `Run` starts the child only through `internal/proctree`, with stderr
  discarded and a bounded wait delay. The caller owns argv, environment and
  stdin; this package never forwards ambient environment by itself
  (`Environment` reads only the variables named in `environment_refs`). On
  cancellation the tree is terminated (request, grace, force) and the failure
  is classified from that record, not from the exit status.
- The owned-process recorder of one execution travels in the context
  (`WithRecorder`, ADR-0083), read by `Run` only: adapters are shared between runs
  and must pass their context down to `Run`, never store a recorder.
- `Run` returns `*Error` with a `Stage` for start, shutdown, cancellation and
  unsupported platforms. It carries no provider wording or diagnostic codes;
  the adapter maps `Stage` to its own typed error and copies `Termination`.
  Any other failure is the child's wait error. `Error.Diagnostic(cli)` is the
  one stage-to-code mapping with safe, cause-free messages; an adapter adds its
  own code prefix.
- Each CLI adapter's `runProcess` is one `RunDiagnosed` call with its CLI name
  and `fail`, which must return an `*agent.ExecutionError` with the adapter's
  code prefix. `RunDiagnosed` calls `fail` only for a classified `*Error` and
  copies the termination record onto the result; the child's own wait error
  is returned unchanged. The shared cancellation/cleanup check each adapter
  runs from its `process_test.go` is
  `internal/agent/adaptertest.CheckOwnedChildCleanup`.
- `LimitedBuffer.Write` always reports the full length so `io.Copy` is not
  cut short; callers must check `Overflow`. `UniqueJSON` rejects invalid
  UTF-8, duplicate keys, nesting beyond 64 and trailing values.
- `NewPrivateDir` creates the directory 0700 outside the workspace and only
  names the variables an adapter points into it (`DirVars`); the adapter owns
  the variable names and the diagnostic code of a `*PrivateDirError`. A failed
  `RemovePrivateDir` must always be reported: the directory may hold credentials.
- `UserHome` skips an entry only in the ancestor directory equal to the
  symlink-resolved home and only for the entries the adapter names; its zero
  value (no, relative or unresolvable home) skips nothing. Adapters never ask
  it about the workspace root. The home path comes from the composition root.
- `GitEvidence` carries the adapter's `Fail` constructor; it only passes the
  code suffixes `workspace` and `git` with fixed, cause-free messages, so each
  adapter keeps its own `<prefix>_workspace`/`<prefix>_git` kinds. A nil
  `Workspaces` fails `Canonical`; a nil or nil-pointer guard fails `Guard`
  before the child starts. `cmd/tarmind/gitevidence.go` implements the port
  over `internal/gitstate` for every adapter row.
- `BuildPrompt` and `ResultContract` keep the exact texts every CLI adapter
  sent and returned before #273; the adapter passes only its trailer, size
  bound, two envelope messages and `Fail` (code `result`). Where the result
  object comes from (`structured_output` or the final assistant message)
  stays in the adapter. Codex keeps its own prompt and result code (a
  different shape, not a copy).
- `Detector.Detect` reports a missing binary as unavailable (no error, no
  probe) and fails closed through the adapter's `Fail` on anything else:
  `unsupported_platform` off Darwin/Linux; `detection` for a relative or
  non-executable binary, an unmatched version, or a probe that fails, exceeds
  10 s or writes more than 1 MiB (message `<Name> capability probe failed or
  exceeded bounds; <Remedy>`, cause kept); `unsupported_capability` with the
  first `FlagCheck` whose flags are not all words of the help output. Probes run
  through the adapter's `Run` with `Dir` and HOME set to a private HOME from
  `NewHome("")`, only the adapter's `Environment`, and `RemoveHome` always runs
  afterwards (its failure is ignored: the probe environment carries no
  credentials). The adapter supplies every name, flag list, regex, help argv and
  message; the mechanism adds no provider wording.
- Keep Codex-, Claude- or any provider-specific flags, parsing and messages
  out of this package.

Run `go test ./internal/agent/...` (process tests need Darwin/Linux) and
`go test -race ./internal/agent/cliproc/...` after process changes. Update this
guide when a named owner or contract changes.
