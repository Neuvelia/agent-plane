# CLI and sidecar composition guidance

The root `AGENTS.md` applies here. This file adds rules for
`cmd/tarmind/` source and tests. This package assembles the Go engine,
adapters, store and local API, then presents their results. It does not own
graph semantics, scheduler transitions or event schemas.

## Find the owner

| Concern | Start here |
| --- | --- |
| Process entry and broken pipes | `main.go` |
| Signal counting (1st interrupt, 2nd escalate, 3rd default; SIGHUP only interrupts), `--cancel-grace` and `--run-timeout` | `signals.go`, `cancelgrace.go`, `runtimeout.go` |
| Wait for the signal of a terminal that closed (approval prompt, `--watch`, stdin of `serve`; ADR-0091) | `hangupwait.go` |
| Command routing, `run` flags and preflight | `cli.go` |
| What `run` and `runs resume` share: runtime options, executor, watch, writer close, exit codes, output | `runshared.go` |
| `runs resume` (F3.3 T4b-2): flags and order (`resumecmd.go`), preconditions and composition (`resumeprepare.go`), planner facts and values (`resumeplan.go`), manifest revalidation and workspace directory (`resumelaunch.go`), refusals and warnings (`resumereport.go`), masking of secret values in what the command prints by itself (`resumesecrets.go`), the refs of an isolated run (`resumeisolation.go`) | `resume*.go` |
| `POST /runs/{id}/resume` (F3.3 T9): the preconditions it shares with the command (`resumecheck.go`), the limits of `serve` and the execution (`serveresume.go`), HTTP answers of the refusals (`serveresumerefusals.go`) | `resumecheck.go`, `serveresume*.go` |
| Shared CLI/API static diagnostics | `validation.go` |
| `graph import` (F0.1a, ADR-0069): report and errors on stderr, `--json` ones on stdout only with `--output`; exit 0, 1, 2 or 3 | `graphimport.go` |
| Typed `--input` and named-environment redaction values | `inputs.go` |
| `run --adapter` requires `--redact-env` for set Agent `environment_refs` (ADR-0058) | `agentenv.go` |
| Human and watch rendering | `output.go` |
| CLI JSON schema and typed output conversion | `json.go` |
| Concrete Shell, Gate and Agent executor composition | `adapters.go`, `cli.go`, `serve.go` |
| `--worktree-root`/`--retain-worktrees` and the Git `WorkspaceManager` adapter (F3.1) | `workspaces.go` |
| CLI adapter constructors and `--opencode-model`; the one Git evidence port every CLI adapter row shares (`gitEvidence` over `internal/gitstate`, a nil guard fails closed) | `cliadapters.go`, `gitevidence.go` |
| Local or interactive human decisions | `approvals.go` |
| `runs list/show` and stored-run replay | `runs.go` |
| The refusal of an output in `/dev` or `/proc`, in the writer that `runs artifact`, `runs export` and `graph import` share | `outputguard.go` |
| `diagnostics` (F3.11, ADR-0076): flags, `--output`, and the mapping of the store, capability report and self-check onto the allowlist of `internal/app/diagnostics` | `diagnostics.go` |
| `runs orphans`, the `processes` report of `runs show`, the `serve` start line and the real process table (F3.4 O4, ADR-0083) | `orphans.go`, `orphansreport.go`, `orphansrender.go`, `orphansserve.go`, `hostprocesses.go` |
| `runs orphans --terminate` (F3.4 O5) | `orphansterminate.go`, `orphansterminaterender.go` |
| `runs list` and `runs show`, the message for an unknown run ID that every `runs` command shares (`explainUnknownRun`), the warning for a named store that does not exist | `runs.go` |
| `runs prune` and retention at `serve` start (F3.2) | `prune.go` |
| The owned-process record of a run and its recorders (F3.4 O3) | `processrecord.go` |
| The process facts of the resume preconditions (F3.4 O6) | `resumeprocesses.go` |
| Loopback server setup, persistence and start callback | `serve.go` |
| `serve` refuses an Agent node whose workspace is not a registered repository (ADR-0060 4.2, F2.14) | `workspacecheck.go` |
| Shared limit of Git checks across all requests of `serve` (not for runs; ADR-0073 amendment) | `gitchecks.go` |

## Preserve these contracts

- Keep the CLI as a caller of `graph`, `runtime`, `events`, concrete
  executors and `store`. `graph validate` and API/document validation use
  the same side-effect-free `validateGraph` path: graph rules first, then
  Shell, Gate and Agent config checks in node-ID order. Preserve diagnostic
  codes, locations and order, including `E_NODE_CONFIG_INVALID`. `run`
  validates graph, bindings and typed inputs before execution; runtime
  preflight remains the authority for execution capability. An invalid
  graph must not start a process.
- Preserve exit codes 0 success, 1 internal or presentation failure, 2
  usage, 3 graph/preflight error, 4 started-run failure and 130 signal
  cancellation (also when the cancelled run's output cannot be written).
  `main.go` ignores SIGPIPE so closed output pipes become reportable write
  errors. `signals.go` counts SIGINT/SIGTERM/SIGHUP: the first cancels the context
  with the typed cause `interrupt` (ADR-0028) and starts the graceful stop, the
  second SIGINT/SIGTERM (never a SIGHUP) closes the escalation channel (`proctree.Policy.Escalate`, skips the
  rest of the grace) and restores default SIGINT/SIGTERM handling so the third
  ends the process. A SIGHUP ignored at start (`nohup`) is never registered. The
  cause says whether the first signal was a SIGHUP (`run.CancelCause.Hangup`); the runtime then suspends a run that
  stores accepted values (ADR-0091): `run.RunInterrupted`, exit 130, no `run_finished`. Whatever reacts to the end of
  a terminal stream must first wait with `hangupWait`, or a closed terminal would cancel such a run. `run` and `serve` take `--cancel-grace` (default 5s, at most 10m)
  and hand one `proctree.Policy` to every Shell, Gate and adapter row
  (`adaptersFor`, `selectExecutor`); `TimeLimits.AbandonBound` is grace + 2s. On Windows the grace applies to Shell nodes (CTRL_BREAK, then `TerminateJobObject`; capped at 0.5s without a console; F3.4a); Agent adapters do not run there yet.
  `serve` cancels its runs with the `interrupt` cause when it stops, never a
  bare cancel.
  `serve` registers an adapter only through `--<id>-bin` (and `--opencode-model` for
  the OpenCode row), built by the same `adapterRow.runAdapter` as `run` (ADR-0060);
  the set is fixed at start (`serveAdapters`). `POST /runs` composes the Agent start
  checks in `agentchecks.go` and `workspacecheck.go` (4.1 redaction, 4.2 workspace,
  4.3 registration, 4.4 `Detect`, in that order); `internal/api` holds none of them.
  `tarmind adapters --json` prints the table as names only (ADR-0062): it reads no
  environment value and runs no adapter.
  `run` (not `serve`) takes `--run-timeout`, a cap that can only shorten the
  graph's `limits.run_timeout_seconds` (`TimeLimits.RunTimeoutCap`, effective
  limit = the shorter of the two; a longer flag has no effect; a non-positive
  or malformed value is a usage error, exit 2). The graph file and its hash are
  untouched; the run ends `cancelled` with reason `run_timeout`, exit 124, like
  a graph limit. The human renderer adds `, forced after N.Ns` to a node's
  terminal line when its `process_terminated` event has method `forced`
  (N = `elapsed_ms`, request to verified empty); `--json` is unchanged.
  `--json` emits one final `cli_schema_version: 1` document; it cannot be
  combined with `--watch`. Keep human text off JSON stdout, typed outputs
  explicit, and empty diagnostics/output collections stable. The renderer
  consumes events; it must not infer a second execution state machine.
- `--watch` consumes a bounded live prefix while work runs, then replays
  retained events with sequence greater than the last delivered event.
  Preserve no-duplicate tail rendering and explicit progress-omission
  evidence. A failed live output writer cancels the run and drains events;
  an externally cancelled run must finish even if output remains blocked.
  Current delivery is bounded and asynchronous under ADR-0011; the older
  synchronous delivery description in ADR-0007 is historical.
- `--input` preserves declared graph value types. `--redact-env NAME`
  reads a set local environment variable and passes its non-empty value to
  runtime redaction without placing it in argv. With `--store-dir`, refuse a
  graph whose raw bytes or parsed strings contain such a value before starting
  the run; the store snapshots exact graph bytes and does not redact them.
  With any `--adapter`, `run` stops with a usage error naming every set
  variable an Agent node's `environment_refs` names that `--redact-env` does
  not (ADR-0058, all adapters); unset names deliver nothing and are exempt.
  `run` stores history only when opted in, whereas `serve` stores runs in
  `.tarmind/runs` by default. A CLI persistence failure still presents
  the run result but exits 1; a served-run storage failure cancels the run
  and stops forwarding events to clients.
- `--resumable` (F3.3 T1, `resumable.go`) is composed here for `run` and `serve`:
  the store writer with the launch manifest, and the runtime's `AcceptedValues`.
  A new launch flag that changes how a run executes belongs in `launchSettings`,
  or a resume would silently drop it. Its store lies outside the workspace of
  every shared Agent node (`storeplacement.go`, ADR-0070 amendment 2026-12-26),
  and `runs resume` starts only binaries its own flags name.
- Keep `serve` bound to loopback with the one-line JSON port/token handshake
  on stdout; do not log or put the token in a URL. The API package owns
  request authentication, route checks, replay and decisions. This package
  composes the store sink before client delivery: `Writer.Append` succeeds
  before forwarding, and a failed append is never forwarded. Progress/log
  writes may still be lost after process kill before their next sync; see
  `internal/store/AGENTS.md`.
  `serve` exits when stdin closes and cancels active runs. `run` selects
  adapters with the repeatable `--adapter codex|claude|cursor-agent|gemini|grok|copilot|opencode`, each paired with its
  `--codex-bin`, `--claude-bin`, `--cursor-agent-bin`, `--gemini-bin`, `--grok-bin`, `--copilot-bin` or `--opencode-bin` (a bare bin flag or an empty `--adapter` is a
  usage error); `opencode` also requires `--opencode-model PROVIDER/MODEL` (an adapter-table `option`, ADR-0057);
  `serve` registers adapters as described above (ADR-0060); its `--redact-env`
  redacts recorded values and run results (ADR-0023) and is the set that start
  check 4.1 reads (ADR-0058). Preserve the narrow Electron/API boundary in the owning
  packages when changing this composition.

- Workspace isolation (F3.1, F3.1c) is composed only here: `workspaces.go` adapts
  `internal/worktree` to the runtime port and builds it only for a graph that
  sets `isolation: worktree`, so other graphs do no Git or directory work. The
  worktree root defaults to the user cache directory, must be absolute and is
  created only after source preflight passes. `--json` gains an optional
  `workspace_isolation` object (absent without isolation; envelope version
  stays 1); human output states the base commit, refs, retained paths and that
  a worktree is not a sandbox. `serve` accepts the same flags, adds no endpoint,
  and cannot run Agent nodes in this slice, so an isolated graph stops at the
  Agent preflight there; a graph that isolates only Shell units runs.

Read `docs/features/F0.7-cli-runner.md`,
`docs/adr/0007-cli-runner-contract.md`,
`docs/features/F1.3-unified-streaming.md`,
`docs/adr/0011-bounded-normalized-progress.md`,
`docs/features/F2.9-run-store.md`,
`docs/features/F2.5-live-map.md`, and
`docs/adr/0019-local-run-store-and-loopback-api.md` for the command and
delivery contracts. For current validation parity read
`docs/features/F2.4-graph-validation-ui.md` and
`docs/adr/0021-local-graph-document-api-and-write-trust.md`. Read the
relevant feature spec and ADR when changing an Agent, Gate, loop or human
decision path. A CLI JSON, exit-code, storage or serve trust-boundary change
needs a feature spec and, where required by root policy, an ADR.

## Process reports (ADR-0083)

`runs orphans --terminate` is the only command that signals processes it did not
start. It takes the run lock, reads, classifies, asks `orphans.Select` and calls
`proctree.TerminateRecorded`; it decides no proof itself. Its tests replace `stop`
unless every process involved was started by the test.

The reports only report: they send no signal and write no file (no snapshot
refresh, so they never call `store.List`). A held run lock is the whole answer.
Never print the boot identity, and quote node IDs: the record is untrusted. No
text may claim that nothing else is running. Windows writes no record and says
so. Classification is in `internal/app/orphans`; this package only maps the
stored segments, supplies the process table and prints.

`run` and `serve` also write the record (O3): `processrecord.go` switches it on
for the run's writer before the first event and composes every executor with it.
A new executor or process start of a run must get its recorder there, or a clean
looking record hides it. The Git helpers of worktree isolation get theirs
through `processRecorders.isolation`, called after `recordProcesses` because
the manager is composed before it; `gitWorkspaces.ForNode` names the node. The
record, the watch renderer and the other warnings share one locked stderr per
command.

For a resumed run (F3.4 O6): `runs resume` reads `resumeProcessFacts` while the
`Reopening` is held, plans with them, then takes its `DeferredWriter` and passes
that to `recordProcesses`.

`--approve` / `--reject` of a resume go to the runtime in the plan;
`cliDecisions` only prompts for the other human nodes.

`runs resume` appends nothing before every precondition passed, and treats the
manifest as untrusted: a new launch setting needs its check in `restoreLaunch`.
It changes the process working directory to the recorded workspace, so resolve
every path of the command line before that. Anything both `runs resume` and the
API route need belongs in `resumecheck.go`; what differs per process is a
`resumeHost`. `serve` never changes its directory or environment, and a new
launch setting that could widen what it was started with is settled in
`serveHost.settle` or `checkStarting`. The route releases a run lock it wired
only through `serveResumer.release`, and no refusal quotes the content of a
graph file that does not parse (`unparsedGraph`). A new refusal needs its HTTP answer in
`serveresumerefusals.go` and a row in `TestResumeAPIMatchesCLIRefusals`. A path the manifest names is read
only as a regular file (`readGraphFile`). Whatever it prints that did not pass
the runtime's redactor (file names in refusals and warnings, Git messages, a
finishing resume's output) goes through `secretMask`.

## Choose regression tests

- Routing, errors, JSON shape, redaction and typed inputs: `cli_test.go`,
  `inputs_test.go`, `integration_test.go`.
- Shared diagnostics and API parity: `validation_test.go`,
  `parity_corpus_test.go`.
- `graph import` report streams, exit codes and determinism: `graphimport_test.go`;
  running imported graphs: `graphimport_run_test.go`; `foreach`, human nodes
  and `--workdir`: `graphimport_slice2_test.go` (golden graph in `testdata/agentctl`).
- Watch ordering, progress omission, broken pipes and cancellation:
  `output_test.go`, `progress_test.go`, `integration_test.go`.
- Store opt-in, replay, secrets and failure precedence: `store_test.go`.
- `kill -9` of a running CLI (durable prefix, live `running` then `interrupted`,
  lock not inherited by node processes) and persist-before-deliver across
  processes: `crash_test.go` (helper processes `TestCrashHelperProcess`,
  `TestCrashEventsHelperProcess`).
- The diagnostics report: golden document `diagnostics_test.go`, planted-text test
  `diagnostics_privacy_test.go`. A new field is a deliberate contract change (ADR-0076).
- `runs prune`, its exit codes and the serve-start retention: `prune_test.go`.
- The resume route against the command, over `serve` processes and its limits:
  `resume_api_test.go`, `resume_api_unix_test.go`, `resume_api_limits_test.go`.
- Process reports: `orphans_test.go` (fake process table, store unchanged),
  `orphans_unix_test.go`, `orphans_linux_test.go` (real processes).
- Termination: `orphansterminate_test.go` (fake `stop`), `orphansterminate_unix_test.go`,
  `orphansterminate_linux_test.go` (real processes of the test).
- Which processes a run records: `processrecord_unix_test.go`,
  `processrecord_test.go`, `processrecord_windows_test.go`; Git helpers of
  isolation: `gitrecord_unix_test.go`, `gitrecord_linux_test.go`.
- Worktree isolation flags, JSON/human result, exit codes and the
  no-isolation golden guard: `isolation_test.go`; Shell units:
  `isolation_shell_test.go`.
- Server handshake, persistence, invalid graphs and shutdown:
  `serve_test.go`.
- Executor selection and human prompts: `adapter_test.go`,
  `approvals_test.go`, `human_test.go`.

Run `go test ./cmd/tarmind/...` before `make check`. For process lifecycle,
streaming or cancellation changes, also run the relevant built-binary and
cross-package tests and a race check. Update this guide when a named owner
or contract changes.

## Attempt diff capture (`--record-diffs`, F2.8b, ADR-0026)

`run` and `serve` accept `--record-diffs` (default off). `attemptdiff.go` is the
only place that composes `internal/adapter/attemptdiff` behind
`runtime.AttemptDiffer`, and only for graphs with a loop Agent node, so other
graphs open no session and no scratch directory. The flag prints a one-line
notice on stderr; redaction of file content and paths comes from `--redact-env`.
In `serve` the flag is fixed at startup and every run opens its own session.

## Secret delivery (F3.8, ADR-0029)

`secrets.go` is the only place that builds the `env` secret provider
(`envsecrets.Provider{Lookup: os.LookupEnv}`); `run` and `serve` both pass it as
`Options.SecretResolver`, so `serve` reads its own process environment when a
run starts and keeps no resolved value between runs. `executors.go` chooses the
executor for both (adapter flags, remedies and constructors are rows of
`adaptertable.go`, built per command by `installedAdapters()` and passed explicitly, never a global; a new adapter is one row plus its package, and a row either hands the shared Git guard to its adapter, which `TestGuardedAdapterRowsRunTheSharedGitGuard` checks, or states in `unguarded` why not): a plain Shell graph keeps the bare `shell.Executor{}`, but a
graph with any `secret_env` node, loop or non-Shell node gets `nodeExecutor`,
the only composed executor that hands `ExecutionObservation.SecretEnv` to Shell
(`ReceivesSecret(node, variable)` is true for every `shell` node, and for an
`agent` node only when its registered adapter accepts that variable, ADR-0101). The CLI document
prints `run.Result` as the runtime presents it: with an active redaction set the
runtime already masked the outputs and `Failure.Err` (C4.5), so `cliOutput`
only maps `PortValue.Redacted`/`Withheld` (`redacted: true`; a withheld value
is `null` and keeps its declared type; `cli_schema_version` stays 1).
