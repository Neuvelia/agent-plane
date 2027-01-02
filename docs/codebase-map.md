# Codebase map for development

This document maps the current checkout to the contracts used when changing
Tarmind. It is for contributors and coding agents; it does not define a new
product feature. Read the relevant feature spec and ADR before changing a
durable contract.

## Where a change belongs

| Area | Owns | Start here |
| --- | --- | --- |
| `internal/domain/graph` | Graph definition types, semantic validation, bindings, value types and graph versioning | `definition.go`, `validation.go`, `bindings.go` |
| `internal/domain/events` | Typed event payloads, schema compatibility, ordering and delivery | `event.go`, `delivery.go` |
| `internal/domain/resume` | Pure planner of `runs resume` (F3.3 T3, ADR-0070): node classification from the log, `--retry` and decision flags, elapsed run time, integration-ref comparison, the preconditions on live processes with their warnings (ADR-0083 decision 7), what abandoned node runs left outside their scope (`RetryLeftovers`, F3.3-Q14), the refusal to rerun a node that an enforced policy had blocked and the typed `E_RESUME_*` refusals; `Check` verifies a plan against its log for `runtime.Resume` | `plan.go`, `history.go`, `recorded.go`, `leftovers.go`, `leftovershared.go`, `leftovercheck.go`, `processes.go`, `refusal.go` |
| `internal/domain/run` | Run and node states with legal transitions, results, approval requests, correlation and feedback values | `state.go`, `result.go` |
| `internal/domain/scope` | The one F1.8 scope matcher shared by the Gate and policy: rule normalization, path matching and strict pattern-form rejection (F3.9a T2) | `scope.go` |
| `internal/domain/secrets` | Secret reference grammar, ambient-bypass rule, redaction forms, and the `Value` type that never formats or marshals its plaintext (F3.8, ADR-0029) | `ref.go`, `value.go`, `scan.go`, `errors.go` |
| `internal/adapter/agentctl` | F0.1a translation of agentctl YAML v1 into domain graph types: strict source parser, placeholder quote scanner, static `foreach` expansion, human nodes and import report; reads and writes text only (ADR-0069) | `mapping.go`, `scan.go`, `source.go`, `expand.go`, `splice.go` |
| `internal/adapter/envsecrets` | The `env` secret provider: reads the runner environment behind `runtime.SecretResolver`; imported only by `cmd/tarmind` (F3.8) | `provider.go` |
| `internal/adapter/confine` | Kernel confinement of a Shell command and of a `test_command` check (F3.9b T8 and T9, F3.9f, ADR-0094, ADR-0096, ADR-0068): the runner starts its own binary as a helper that applies Landlock, in new user and network namespaces for `network: off`, and becomes the command; Linux only; imported only by `cmd/tarmind` | `doc.go`, `confine_linux.go`, `helper_linux.go`, `landlock_linux.go`, `namespaces_linux.go`, `probe_linux.go`, `terminal_linux.go` |
| `internal/adapter/secretscan` | File-only scan of named workspace files for granted secret values (F3.8 requirement 13): never follows symlinks, bounded, reports paths and secret names only; unix only; imported only by `cmd/tarmind`, which joins it with `internal/gitstate` in `secretscan.go` (C4.7b) | `scan_unix.go`, `confine_unix.go` |
| `internal/adapter/yamlgraph` | YAML parsing of graph definitions into the domain types | `yamlgraph.go`, `dto.go` |
| `internal/adapter/yamlgraph/edit` | The graph editor engine: in-memory, fidelity-preserving YAML operations (ADR-0020), served by the API | `apply.go`, `ops.go`, `doc.go` |
| `internal/adapter/system` | Wall clock and random run identifiers behind engine ports | `system.go` |
| `internal/app/diagnostics` | The allowlisted F3.11 diagnostics document and the checks every untrusted string passes before it enters it (ADR-0076); reads through consumer-owned ports | `report.go`, `build.go`, `allow.go` |
| `internal/app/cleanup` | Pure rules for removing what isolated runs left: what a log records, which run, worktree and ref may be removed and why not (ADR-0095); observed and applied by `cmd/tarmind` (`worktrees*.go`) | `record.go`, `verdict.go` |
| `internal/app/orphans` | Pure classification of an owned-process record against a process table: runner and entry states, the tally of the `serve` start line, the choice of what an explicit termination may signal, and the facts of the resume preconditions (ADR-0083 decisions 3 to 5 and 7) | `classify.go`, `record.go`, `tally.go`, `select.go`, `resume.go` |
| `internal/app/usage` | Usage of a run's Agent calls from its `usage_recorded` events, with node and run totals: unknown is never 0 and costs are added as decimals only within one node (F3.10a); used by `runs show`, mirrored by `desktop/src/usage.ts` | `usage.go`, `total.go` |
| `internal/app/trace` | Event collector that retains lifecycle, evidence and bounded logs | `collector.go` |
| `internal/testenv` | Test-only platform guards and the independent secret byte-scan oracle (`AssertNoSecretBytes`) used by the F3.8 tests | `testenv.go`, `secretscan.go` |
| `internal/archtest` | Test that enforces the layer dependency rules over production imports, plus the non-baselinable rule that only `cmd/tarmind` imports secret providers. Also repository rules: the old product name is gone (ADR-0092), actions in workflows are pinned by commit (REL1-AC9), and the release workflow keeps its trigger, permissions and draft (REL1-AC14) | `archtest_test.go`, `baseline.txt`, `oldname_test.go`, `actionpins_test.go`, `releaseworkflow_test.go` |
| `internal/fields` | Field descriptor types for node configuration; each validator owns and exports its descriptors (`ConfigFields`, `OutputPorts`) | `fields.go`, `fieldstest/` |
| `internal/runtime` | Run and node states, scheduling, bounded attempts, acceptance, observation, human decisions and opt-in value recording; `secret_grants.go` hands granted secrets only to the assigned node, never to a loop's embedded Gate (F3.8); `Resume` continues an interrupted run from its log, human waits included (F3.3 T4b-1, T5) | `scheduler.go`, `schedule.go`, `resume.go`, `resume_human.go`, `loop.go`, `unit.go`, `values.go`, `secret_grants.go` |
| `internal/agent` | Provider-neutral Agent node execution contract and adapter selection, plus the `GitGuard` port every file-writing adapter uses | `contract.go`, `executor.go`, `gitguard.go` |
| `internal/agent/codex` | Installed Codex CLI process and result/progress translation | `adapter.go` |
| `internal/agent/claudecode` | Installed Claude Code CLI (`claude -p`, `stream-json`) process, argv/env construction, Git evidence and progress translation; file tools only, no Bash in v1 (ADR-0051) | `adapter.go` |
| `internal/agent/cursor` | Installed Cursor CLI (`cursor-agent -p`, `stream-json`) process, argv/env, private permission file, workspace configuration check, Git evidence and progress translation; file tools only, no Shell in v1 (ADR-0053) | `adapter.go` |
| `internal/agent/gemini` | Installed Gemini CLI (`gemini -p`, `stream-json`) process, argv/env, private system settings file, workspace configuration check, Git evidence, final-message rebuild and progress translation; file tools only, no Shell in v1 (ADR-0054) | `adapter.go` |
| `internal/agent/grok` | Installed Grok Build CLI (`grok -p`, `stream-json`, `--json-schema`) process, argv/env, workspace and ancestor configuration check, tool allowlist check, Git evidence and progress translation; file tools only, no shell in v1 (ADR-0055) | `adapter.go` |
| `internal/agent/copilot` | Installed GitHub Copilot CLI (`copilot -p`, `--output-format json`) process, argv allow/deny flags with the built-in GitHub MCP server off, workspace and ancestor configuration check, tool-kind allowlist, Git evidence and progress translation; file tools only, no shell in v1 (ADR-0056) | `adapter.go` |
| `internal/agent/opencode` | Installed OpenCode (`opencode run --format json --model PROVIDER/MODEL`) process, argv/env, private `OPENCODE_CONFIG` file, workspace and ancestor configuration check, tool allowlist, Git evidence, step-based result and progress translation; file tools only, no Shell in v1 (ADR-0057) | `adapter.go` |
| `internal/agent/model` | Library parts of the future tool-less `model` adapter (F1.6b, ADR-0066): endpoint and loopback classification, egress consent and secret scan, bounded prompt, one chat completion over HTTP, and parsing and writing the edit reply inside exact allowed files; a private adapter joins the two, with no product caller | `adapter.go`, `client.go`, `prompt.go`, `egress.go`, `scan.go`, `response.go`, `apply.go` |
| `internal/agent/cliproc` | Shared CLI process launch and failure mapping (`RunDiagnosed`), private HOME/config directory, bounded capture buffer, strict JSON check, the Git evidence port (`Workspaces`, `GitEvidence`, `WorkspaceRelative`), Git guard handling, capability detection (`Detector`), the stdin prompt layout (`BuildPrompt`), the `{summary, artifacts}` result contract (`ResultContract`) and the termination-record copy (`WithTermination`) used by the CLI adapters; each adapter keeps only the port aliases and `evidence()`, binding its error prefix, in `git.go`, its detection data (version regex, required flags, help argv, messages) in `detect.go`, and its prompt trailer and result messages in `prompt.go`/`result.go` (#273) | `run.go`, `process_owned.go`, `diagnose.go`, `privatedir.go`, `buffer.go`, `json.go`, `evidence.go`, `guard.go`, `detect.go`, `prompt.go`, `result.go`, `termination.go` |
| `internal/shell` | Shell node process execution and configuration; `Request`/`Run` carry the granted `secret_env` values and require a grant for every configured variable (F3.8) | `executor.go`, `request.go`, `secret_env.go` |
| `internal/gate` | Deterministic, read-only checks | `executor.go`, `config.go` |
| `internal/canonpath` | Canonical form of an existing path on every OS: symlinks, and on Windows junctions, short names and letter case (ADR-0082 section 2) | `canonpath.go`, `resolve_windows.go` |
| `internal/privatedir` | Creates a directory only the current user can use: mode 0700, on Windows an owner and a protected access list; for the run store and the worktree root (ADR-0029, ADR-0082) | `privatedir.go`, `mkdir_windows.go` |
| `internal/yamlguard` | Checks of YAML text that run on the bytes before the YAML library: no `%TAG` directive (ADR-0001) | `directive.go` |
| `internal/gitlocate` | Resolution of the Git binary shared by the engine and the capability report | `gitlocate.go` |
| `internal/proctree` | Neutral process-tree ownership: start a child in its own Unix process group or Windows Job Object, terminate by request, grace, force, verify; liveness is judged per thread; reads process identities and offers a recorder for owned processes, implemented by `internal/store`, wired by `cmd/tarmind` and classified by `internal/app/orphans`; `TerminateRecorded` stops a recorded group for `runs orphans --terminate` (ADR-0028, ADR-0059, ADR-0083; Windows ownership is F3.4a, Shell only so far) | `proctree.go`, `proctree_unix.go`, `proctree_windows.go`, `policy.go`, `identity.go`, `groups.go`, `recorder.go`, `recorded_unix.go` |
| `internal/gitstate` | Hardened Git runner, Git-observed workspace baselines and changes, what abandoned node runs left against their baseline commit (`Leftovers`, F3.3-Q14), Git control locations and the shared Git control-file guard (ADR-0051 §4); an optional process recorder per call (ADR-0083) | `run.go`, `snapshot.go`, `control.go`, `guard.go` |
| `internal/capability` | F2.11 read-only capability report: Git, agent adapters and agent CLIs, with bounded probes (ADR-0025) | `capability.go` |
| `internal/adapter/attemptdiff` | F2.8b content-aware workspace snapshots and snapshot comparison into bounded, redacted `attempt_diff` payloads (behind `runtime.AttemptDiffer`, composed by the CLI) | `snapshot.go`, `compare.go`, `scratch.go` |
| `internal/worktree` | F3.1 linked worktrees: preflight, create, snapshot, `merge-tree` integration, removal and, at resume, adoption of earlier worktrees and the ref reset (behind `runtime.WorkspaceManager`, composed by the CLI); runs its mutating Git with the recorder of the unit (ADR-0083) | `preflight.go`, `worktree.go`, `integrate.go`, `adopt.go`, `resume.go`, `survey.go`, `contents.go` |
| `internal/store` | Local append-only JSONL run history, run lock, summary snapshot, retention and prune, owned-process record (ADR-0083), value files and launch manifest of `--resumable` runs (F3.3 T1) (uses `golang.org/x/sys` for file locks) | `store.go`, `read.go`, `list.go`, `snapshot.go`, `prune.go`, `lock*.go`, `format.go`, `process_*.go`, `value_file.go`, `manifest.go` |
| `internal/api` | Authenticated loopback API: runs, approvals, the graph editor routes (`/graphs/validate`, `/graphs/grants`, `/graphs/open`, `/graphs/stat`, `/graphs/edit`, `/graphs/save`), the requested-permissions route (`/graphs/permissions`), the capability report and the resume route (F3.3 T9) | `server.go`, `dispatch.go`, `resume.go`, `live.go`, `docs.go`, `capabilities.go`, `hub.go` |
| `internal/version` | Build and runtime version metadata | `version.go` |
| `cmd/tarmind` | CLI commands and composition of the engine, adapters, store and API | `main.go`, `signals.go`, `cli.go`, `serve.go` |
| `cmd/tarmind` composition | `secrets.go` builds the `env` secret provider for `run` and `serve`; `executors.go` chooses the bare Shell executor or the composed node executor (needed for loops, non-Shell nodes and `secret_env`); `adaptertable.go` is the table of installed adapters (one row per adapter: flags, remedies, constructor); `cliadapters.go` holds the CLI adapter constructors, which all share `gitEvidence` (`gitevidence.go`), the one Git evidence port over `internal/gitstate`; `processrecord.go` hands the run's owned-process record to the Shell, Gate and Agent executors and to the worktree isolation adapter (`workspaces.go`, mutating Git only) (ADR-0083); `runshared.go` is the composition, exit codes and output that `run` and `runs resume` share; `resume*.go` are `runs resume` (F3.3 T4b-2), with `resumeprocesses.go` reading that record for its preconditions; `resumecheck.go` is what the command shares with `POST /runs/{id}/resume`, composed for `serve` in `serveresume*.go` (T9) | `secrets.go`, `executors.go`, `adaptertable.go`, `adapters.go`, `cliadapters.go`, `gitevidence.go`, `processrecord.go`, `runshared.go`, `resumecmd.go` |
| `desktop/electron` | Sidecar lifecycle, local API token, IPC allowlist and narrow preload bridge | `main.cjs`, `preload.cjs` |
| `desktop/src` | React presentation, typed bridge calls and event-derived run views; the welcome screen and capability panel (`welcome.tsx`, `capabilities.ts`) | `api.ts`, `reducer.ts`, `App.tsx` |
| `desktop/src/editor` | Graph editor: canvas, YAML view, Issues panel, node inspector and template picker, over the graph document API | `EditorScreen.tsx`, `useGraphDocument.ts`, `api.ts` |

Current direct Go imports within this repository (`go list`, production
packages only):

| Importer | In-repository imports |
| --- | --- |
| `canonpath`, `fields`, `gitlocate`, `privatedir`, `version` | none |
| `domain/graph` | `domain/blastradius`, `domain/scope`, `domain/secrets`, `fields` |
| `domain/blastradius` | `domain/events`, `domain/scope` |
| `domain/secrets` | none |
| `domain/scope` | `domain/events` |
| `adapter/agentctl` | `domain/graph`, `yamlguard` |
| `adapter/envsecrets` | `domain/secrets` |
| `adapter/secretscan` | `domain/secrets` |
| `domain/run` | `domain/events`, `domain/graph` |
| `domain/resume` | `domain/events`, `domain/graph`, `domain/run` |
| `adapter/yamlgraph` | `domain/graph`, `yamlguard` |
| `adapter/yamlgraph/edit` | `adapter/yamlgraph`, `domain/graph`, `fields`, `yamlguard` |
| `adapter/system`, `app/trace` | `domain/events` |
| `store` | `domain/events`, `privatedir`, `proctree` |
| `app/diagnostics` | `domain/events`, `domain/run` |
| `app/orphans` | `domain/resume` |
| `gitstate` | `canonpath`, `domain/graph`, `domain/resume`, `domain/scope`, `gitlocate` |
| `worktree` | `canonpath`, `gitstate`, `privatedir` |
| `adapter/attemptdiff` | `domain/diff`, `domain/events`, `gitstate` |
| `capability` | `agent`, `gitlocate` |
| `runtime` | `app/trace`, `domain/events`, `domain/graph`, `domain/run`, `domain/secrets`, `gitlocate`, `gitstate` |
| `agent` | `domain/events`, `domain/graph`, `domain/run`, `domain/secrets`, `fields`, `runtime` |
| `agent/codex` | `agent`, `domain/events`, `gitstate` |
| `agent/claudecode` | `agent`, `agent/cliproc`, `domain/events`, `domain/secrets`, `proctree` (production imports only; tests also import `domain/graph`, `domain/run` and `gitstate`; the Git guard reaches it as `agent.GitGuard` from `cmd/tarmind`) |
| `agent/cursor` | `agent`, `agent/cliproc`, `domain/events`, `domain/secrets`, `proctree` (production imports only; tests also import `domain/graph`, `domain/run` and `gitstate`; the Git guard reaches it as `agent.GitGuard` from `cmd/tarmind`) |
| `agent/gemini` | `agent`, `agent/cliproc`, `domain/events`, `domain/secrets`, `proctree` (production imports only; tests also import `domain/graph`, `domain/run` and `gitstate`; the Git guard reaches it as `agent.GitGuard` from `cmd/tarmind`) |
| `agent/grok` | `agent`, `agent/cliproc`, `domain/events`, `domain/secrets`, `proctree` (production imports only; tests also import `domain/graph`, `domain/run` and `gitstate`; the Git guard reaches it as `agent.GitGuard` from `cmd/tarmind`) |
| `agent/copilot` | `agent`, `agent/cliproc`, `domain/events`, `domain/secrets`, `proctree` (production imports only; tests also import `domain/graph`, `domain/run` and `gitstate`; the Git guard reaches it as `agent.GitGuard` from `cmd/tarmind`) |
| `agent/opencode` | `agent`, `agent/cliproc`, `domain/events`, `domain/secrets`, `proctree` (production imports only; tests also import `domain/graph`, `domain/run` and `gitstate`; the Git guard reaches it as `agent.GitGuard` from `cmd/tarmind`) |
| `agent/cliproc` | `agent`, `domain/secrets`, `proctree` (tests also import `domain/run`) |
| `shell` | `domain/graph`, `domain/secrets`, `fields` |
| `gate` | `domain/events`, `domain/graph`, `domain/scope`, `fields`, `gitstate`, `runtime` |
| `api` | `adapter/yamlgraph`, `adapter/yamlgraph/edit`, `canonpath`, `capability`, `domain/events`, `domain/graph`, `domain/run`, `fields`, `runtime`, `store` |
| `cmd/tarmind` | composition of the Go packages above |

Keep the core direction: `domain/*`, `gitstate` and `gitlocate` do not import the
runtime (the architecture test enforces the layers); the runtime does not import concrete `agent`, `gate`, `shell`, `api`
or `store` packages. Executor interfaces belong to the runtime because it
consumes them; concrete executors implement them. The API uses runtime
contracts but does not own scheduling. `graph/edit` applies operations in
memory (`adapter/yamlgraph/edit`); the API owns granted file saves. The desktop renderer calls the narrow
preload bridge; Electron main owns the sidecar and loopback API token. The
desktop is a client of that API, not a second execution engine.

## Contracts to preserve during a behavior-neutral refactor

1. **Graph:** parsing and validation remain deterministic. Keep schema-v0
   semantics, diagnostic codes/locations/order, binding resolution and
   semantic hashes stable. See `docs/graph-spec.md` and ADR-0001–0003.
2. **Runtime:** the coordinator owns state and accepted values. Preserve
   readiness from bound inputs, bounded retries, accepted sibling values,
   terminal states and cancellation. Shell and Agent work may execute
   concurrently only under their existing rules. See ADR-0004, ADR-0014,
   ADR-0015, ADR-0017 and ADR-0018.
3. **Events:** keep emitted facts, sequence order, correlation IDs, bounded
   progress, redaction and decoding of older schemas stable. No transition
   may become visible only in a log. Recorded run values stay opt-in,
   redacted before truncation and bounded (ADR-0023). See
   `docs/domain-model.md` and the event-related ADRs.
4. **Process boundaries:** retain explicit argv/environment handling,
   termination on cancellation, bounded observations and secret redaction.
   Git-observed scope checks detect changes after execution; they are not
   filesystem isolation. See ADR-0005, ADR-0010 and ADR-0016.
5. **Local clients and history:** preserve CLI exit/JSON contracts, the
   store's append-only event log, the loopback-only authenticated API and
   the desktop's event-derived state. The renderer must not receive the API
   token or gain process/filesystem access. See ADR-0007 and ADR-0019.

Split behavior changes, public contract changes and migrations into their own
feature PR with a spec and, where required by `AGENTS.md`, an ADR. A refactor
PR should identify which contracts it touches, add a focused regression test
only where existing coverage leaves a real gap, run the narrow checks, then
run `make check` and inspect the complete diff. Desktop changes also require
the checks documented in `desktop/README.md`.

## Development harness versus product runtime

`AGENTS.md`, `prompts/`, `scripts/` and `.github/` guide contributors and
coding agents working on this repository. They are separate from the
Tarmind graph/runtime product under `internal/`. A developer's Git
worktree is not the product's workspace isolation (F3.1, `internal/worktree`), and
neither worktrees nor instructions are a security sandbox for untrusted code.
