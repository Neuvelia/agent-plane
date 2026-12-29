# ADR-0060 - `serve` executes Agent nodes with adapters configured at sidecar start

**Status:** accepted (owner, 2026-12-03, #283 D3=A; D1=A and D4=A shape the desktop side; F2.13 decision 2=A,
2026-12-03, adds the registered-workspace check of decision 4)
**Date:** 2026-12-03
**Amends:** ADR-0019 (the sidecar stops being adapter-free), ADR-0025 decision 4 (`serve --<id>-bin` is no longer
detection only), ADR-0058 decision 5 (the redaction rule now holds in `serve`)
**Amended by:** [ADR-0092](0092-rename-to-tarmind.md) decision 7 (owner, 2026-12-29, #544): the
`AGENTPLANE_CODEX_BIN` fallback is removed before its first release. An agent program comes only from Settings, Agents
**Related:** ADR-0009, ADR-0010, ADR-0021 (grants), ADR-0024 (worktree isolation), ADR-0028 and ADR-0059
(cancellation, process liveness), ADR-0034 (adapter interface), ADR-0051 to ADR-0057 (the CLI adapters), ADR-0062
(provider keys for desktop runs), ADR-0063 (F2.13 repository registration, PR #286),
`docs/features/F2.14-agent-nodes-in-desktop.md`, `docs/features/F2.13-repository-list.md` (PR #286)

## Context

Agent nodes run only from the CLI: `agentplane run --adapter <id> --<id>-bin ABSOLUTE_PATH`. The sidecar the
desktop starts, `agentplane serve`, registers no adapter. `serveExecutor` builds
`selectExecutor(def, table.serveRemedy)` with an empty adapter map, so an Agent node in a served run fails with
"the desktop engine runs no Agent adapter; run this graph with `agentplane run ...`"
(`cmd/agentplane/serve.go`, `cmd/agentplane/adaptertable.go`). `serve --<id>-bin` exists, but it only composes the
capability report (ADR-0025 decision 4). ADR-0058 decision 5 gave the redaction rule for `serve` to the feature that
adds an adapter there, which is F2.14 (#283).

The owner decided on #283 (2026-12-03):

- D3=A: `serve` registers only adapters configured at sidecar start, through the same table and guards as `run`. An
  API request never registers one, and the loopback API cannot change adapter configuration.
- D1=A: the binary is chosen in Settings, then Agents, stored in the desktop's local config and passed to the
  sidecar as `serve --<id>-bin`. `AGENTPLANE_CODEX_BIN` stays as a read-only fallback for one release.

The owner decided on the F2.13 spec (PR #286, 2026-12-03, all option A):

- Decision 1=A: new loopback routes, reachable only from the Electron main process (not on the renderer
  allowlist), register, re-check and revoke a repository folder. The sidecar validates each one with
  `gitstate.CanonicalWorkspace` and holds a bounded, process-local set of registered canonical roots. Main registers
  the stored list again at each sidecar start. ADR-0063 (PR #286) fixes the route shapes.
- Decision 2=A: `serve` refuses an Agent workspace that is not in the repository list, decided here (decision 4.2).
- Decision 3=A: New run shows which listed repository each Agent node uses and writes `workspace` into the graph file
  only after an explicit "Save to graph file". Decision 4=A: the renderer may see a listed repository's path as
  display text only; no bridge call takes a path.

This changes what a holder of the sidecar's bearer token can make the engine do: it can now start a process that
writes files in a workspace. That is a trust-boundary change, so it needs an ADR (AGENTS.md).

Facts this decision rests on, each read in the code on 2026-12-03:

- The adapter table (`adaptersWithin`) is the whole composition-root footprint of an adapter: binary flag, Git guard
  (`sharedGitGuard` via `adapterRow.runAdapter`), option flag (OpenCode `--opencode-model`, ADR-0057 D2) and remedy
  texts. `installedAdapters()` is `adaptersWithin("")`, the production configuration walk to the filesystem root;
  only tests pass a boundary (`WithConfigBoundary`, `configBoundaryKey`).
- `run` validates flags with `adapterFlags.validate` and builds `agent.Executor{Adapters, Remedy}`. It enforces
  ADR-0058 with `requireRedactedAgentEnvironment` before any process starts (`cmd/agentplane/agentenv.go`).
- `agent.Executor` calls `Detect` before each node. For a loop Agent node, `preflightLoops` calls `PreflightNode`
  (and so `Detect`) before `run_started`. For any other Agent node, `Detect` runs after `run_started`, so today a
  broken adapter leaves a failed run, not a refused start.
- The bearer token is printed once on the sidecar's stdout and kept in Electron main. It is never given to the
  renderer, logged or put in a URL (ADR-0019). The renderer reaches `POST /runs` only with `graph_grant` and `inputs`
  (`desktop/electron/allowlist.cjs`).
- The API has no per-run cancel route. A served run is cancelled only when the sidecar's stdin closes (ADR-0019).
  `user_cancel` from the API is an open F3.4 gap (#190).

## Decision

1. **Registration at start.** In `serve`, `--<id>-bin ABSOLUTE_PATH` registers that adapter for execution and also
   feeds its capability row. The flags come from the same rows as `run`. The same `adapterRow.runAdapter` builds the
   same adapter, with the shared Git guard and the production configuration walk (`installedAdapters()`, never
   `adaptersWithin` with a boundary). A row with an option (OpenCode) is registered only when its option is also
   given (`serve --opencode-model PROVIDER/MODEL`, validated by the row's own `validate`). Without the option, the
   binary feeds detection only, and an OpenCode node is refused at start with a remedy naming the missing model.
   A relative binary path or a malformed option is a usage error (exit 2), and the sidecar does not start. A binary
   that is missing or fails `Detect` does not stop the sidecar. Its capability row shows the result, and runs that
   need it are refused (decision 4). `serve` takes no `--adapter` flag: in the sidecar, naming a binary is the opt-in.
2. **Fixed for the life of the process.** The set of registered adapters, their binaries and options are read once
   from the command line. No route, request body, header, environment variable or file read at request time adds,
   removes or changes one. To change an adapter the desktop restarts the sidecar (decision 6).
3. **No adapter configuration through the API.** No route reads or writes binary paths, options or adapter
   environment. The capability report keeps ADR-0025's rule: no path and no environment value. The Electron allowlist
   gains no configuration route.
4. **Checks before a run exists.** `POST /runs` for a graph with Agent nodes runs these checks, in this order, after
   the existing graph and input validation and before the run is created:
   1. the ADR-0058 rule, unchanged: a **set** variable named in any Agent node's `environment_refs` and missing from
      the sidecar's redaction set refuses the start with 422. The message lists the missing names, sorted, and no value;
   2. every Agent node's workspace is a registered repository (F2.13 decision 2=A). The node's `workspace` is
      canonicalised as the Agent contract already does (`gitstate.CanonicalWorkspace`, bounded Git runner) and
      must equal a root in the sidecar's registered set (ADR-0063), whatever the node's isolation. A linked
      worktree the user created by hand is not admitted through its main working tree: it is admitted only when
      it is itself registered, like any other folder (owner, 2026-12-03, #287). The linked worktrees a run
      creates itself (ADR-0024) derive from the admitted workspace and need no registration. Otherwise the start is refused with 422, reason code
      `workspace_not_registered`, the sorted ids of the refused nodes and the remedy "add the folder in Settings,
      Repositories, or choose a listed repository on New run". The response names nodes, not paths. A sidecar
      with an empty set (for example `serve` started by hand, without the desktop) refuses every Agent graph this
      way; Shell-only graphs and `agentplane run` are unaffected;
   3. every adapter that an Agent node names is registered (otherwise 422 with the `serve` remedy, decision 5);
   4. `Detect` of each such adapter reports available. The probes run concurrently under the request's context, each
      with its existing bound (10 s per probe). If one is not available, the start is refused with 422, the reason
      code and the adapter's remedy.

   A refused start writes no run directory, no event and no store record. A request cancelled during these checks
   creates no run. The result is not cached between requests: a binary can be replaced or removed between runs. The
   executor's own `Detect` before each node stays as the second check. The workspace check reads the registered set
   once, at start: revoking a repository later does not stop a run that already started in it. These checks are composed in
   `cmd/agentplane`, as `run` composes ADR-0058; adapters and runtime are unchanged.
5. **Remedy text.** The `serve` remedy for an adapter that is not registered becomes "the engine was started without
   --<id>-bin; in the desktop, choose the <display> CLI in Settings, Agents". The `run` remedies are unchanged.
6. **Changing an adapter restarts the sidecar.** The desktop applies a changed binary, option or adapter environment
   (ADR-0062) by starting a new sidecar with the new flags. A restart closes the old sidecar's stdin and so cancels
   its active runs (ADR-0019). The desktop therefore restarts at once only when no run is active. Otherwise it
   keeps the change as "applies after restart" and offers the restart once no run is active. A restart drops the
   in-memory grants (ADR-0021) and the capability report. The desktop opens its graphs again and checks capabilities
   again.
7. **What a token holder can do.** After this ADR a holder of the token can start an Agent run with any registered
   adapter, in a workspace its graph names that Electron main registered (decision 4.2), with the permissions of ADR-0051 to ADR-0057 (Codex: ADR-0010).
   Before this ADR, the same holder could already run any Shell command, so the token is the unit of authority. It
   cannot choose which executable runs, add an adapter or read an environment value. The renderer is narrowed only
   by Electron main's allowlists, which this ADR does not widen. A compromised renderer can rewrite a granted graph
   (`PUT /graphs/save`) and start it. The confirmation summary on New run (F2.14, D5) is consent in an honest UI,
   not a control against a compromised renderer.
8. **Cancellation.** A served Agent run is cancelled like any served run: through the runtime's context, ending the
   adapter's whole process tree within the bounded shutdown (ADR-0028, ADR-0059). A cancel from the UI needs the
   per-run API cancel that F3.4 owns (#190). This ADR does not define that route.
9. **Platforms.** Every adapter fails closed outside Linux and macOS with `unsupported_platform`. On Windows, decision
   4 refuses the start, and Settings shows the existing status.

Owner decision (2026-12-21, #370, N2 = A): a desktop-started run that is active when the app quits ends as
decision 6 describes for a restart: main closes `serve`'s stdin (and sends it SIGTERM after 1.5 s), and `serve`
cancels the run with reason `interrupt`. If `serve` stops before it records a `run_finished` (for example, it is
killed hard or crashes), the run has no terminal event and reads `interrupted` (derived, F3.2, ADR-0027). After the
app restarts, either outcome counts as the interrupted run being shown. F2.14-AC6 and requirement 15 were reworded
to match; the earlier "reads `interrupted`" did not allow for `serve`'s bounded shutdown. No contract changes.

## Alternatives considered

### Alternative A: let the API set adapter binaries at runtime (#283 D3=B)

Pros:

- No restart to change a binary.

Cons:

- Any token holder could point the engine at an arbitrary executable and run it. The renderer would need a path
  channel that ADR-0021 removed.

Rejected by the owner.

### Alternative B: an explicit `serve --adapter <id>` next to `--<id>-bin`, with `--<id>-bin` alone staying detection only

Pros:

- The flag grammar is the same as `run`, and ADR-0025 decision 4 stays literally true.

Cons:

- A second switch for one choice: in the sidecar, a binary is given only because the user chose it in Settings. The
  desktop would need a separate "enabled" flag to keep in step with the path.

Rejected: the desktop's choice of a binary is the opt-in (D1=A).

### Alternative C: register adapters lazily from the graph

Rejected: the graph would then choose which executable runs. The graph names an adapter id, and the user's
configuration at start names the binary.

### Alternative D: cache `Detect` per sidecar

Rejected: a stale "available" after the binary changed. The cost is bounded and shown as "checking agents".

## Consequences

### Positive

- The seven adapters (Codex and the six CLI adapters) can run from the desktop with the contract, guards, evidence
  and events of `run`.
- A broken or missing adapter refuses the start with a remedy instead of leaving a failed run.
- The sidecar's adapter set is fixed for its life. No API route can change it.
- A served Agent run writes only into a repository that the person added through main's folder dialog, or a linked
  worktree of one. A rewritten graph that names another folder is refused before a run exists.

### Negative / trade-offs

- A token holder can start Agent runs, and a compromised renderer can start a rewritten granted graph (decision 7).
- Changing an adapter needs a restart, which is refused while runs are active.
- `POST /runs` can wait for `Detect` probes: up to 20 s for a CLI adapter, up to 30 s for Codex, and only as long
  as the slowest adapter because they run concurrently.
- Nothing stops two served runs whose Agent nodes share one workspace in shared mode. The runtime serializes such
  nodes only within one run. This matches two CLI runs today. F2.14 lists it as an open question.
- Real-CLI behaviour of the six CLI adapters is still unverified (their AC10 smoke runs are open). This ADR does not
  change that, and the desktop must say so (F2.14, D5).

## Compatibility and migration

Graph schema, event schema and store format are unchanged; a served Agent run emits the same event types as a CLI run.
`serve` gains `--opencode-model`; `--<id>-bin` keeps its syntax and gains execution. A sidecar started without
any `--<id>-bin` behaves as today, except for the remedy text. `POST /runs` gains 422 refusals for the checks of
decision 4.

Implementation note (F2.14, #303): the "request cancelled during these checks creates no run" rule of decision 4 is
implemented as a once-only latch in `internal/api` (`BeginRun`), which the `serve` starter takes right before it
creates the store writer. It therefore applies to every `POST /runs`, Shell-only graphs included: a client that
disconnects before its run began creates no run, where earlier the start went ahead without it. A run that began
is not cancelled by its request leaving. The API contract is recorded in `internal/api/AGENTS.md`.

The canonical spec's `serve` usage line and ADR-0025's flag description are updated by the implementing
PR. ADR-0019, ADR-0025 and ADR-0058 carry an "Amended by ADR-0060" note.

## Validation

Planned in F2.14 against a fake adapter CLI (no real provider):

- `serve` flags: relative path, malformed or missing OpenCode model, unknown flags; `--<id>-bin` registers the
  adapter; the production table without a configuration boundary.
- A served Agent graph emits the same event types and `node_evidence` fields as `run` on the same graph.
- 422 with sorted names and no value for the ADR-0058 rule; 422 with the remedy for an unregistered adapter and for
  a failing `Detect`; 422 `workspace_not_registered` with the sorted node ids and no path for an unregistered
  workspace, for a revoked one, for a subfolder of a registered root and for an empty set, and admission of a
  registered root; refusal of an unregistered linked worktree of a registered root, with and without
  `isolation: worktree`; no run directory or event after any
  refusal; a request cancelled during `Detect` creates no
  run.
- Closing the sidecar's stdin ends a served Agent run's process tree within the bounded shutdown.
- No route changes adapter configuration (route table test). `internal/archtest` stays green.
