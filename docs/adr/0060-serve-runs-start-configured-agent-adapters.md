# ADR-0060 - `serve` runs Agent nodes with adapters configured at sidecar start

**Status:** proposed. Owner decisions D1-D5 = A were taken on issue #283 on 2026-12-03 by the owner's
decision-maker and are recorded below as accepted; the ADR text itself awaits owner acceptance.
**Date:** 2026-12-03
**Amends:** ADR-0019 (the serve/desktop boundary: `serve` stops being adapter-free), ADR-0025 (decision 4: `--<id>-bin` in
`serve` is detection only unless `--adapter` names the adapter), ADR-0058 (decision 5: the redaction rule now holds for `serve`)
**Related:** ADR-0009, ADR-0010, ADR-0021 (grants), ADR-0024 (worktree isolation), ADR-0028 and ADR-0059 (cancellation and
process liveness), ADR-0034 (adapter interface), ADR-0051 to ADR-0057 (the six CLI adapters), `docs/features/F2.14-agent-nodes-in-desktop.md`

## Context

Agent nodes run only from the CLI. `agentplane serve`, the sidecar the desktop starts, registers no Agent adapter:
`serveExecutor` builds `selectExecutor(def, table.serveRemedy)`, whose `agent.Executor` has an empty `Adapters` map, so an
Agent node fails with `the desktop engine runs no Agent adapter; ...` (`cmd/agentplane/serve.go`,
`cmd/agentplane/adaptertable.go`). `serve --<id>-bin` exists but only composes the capability report (ADR-0025). ADR-0058
decision 5 left the redaction rule for `serve` to the feature that adds an adapter there; that feature is F2.14 (#283).

Making `serve` execute Agent nodes changes a trust boundary, so this is an ADR (AGENTS.md, "When an ADR is required":
loopback API, process execution). Facts that bound the decision, each read in the code:

- The sidecar's API takes a graph by `graph_grant` or by `graph_path` (`startBody` in `internal/api/server.go`). Electron
  main's allowlist lets the renderer send only `graph_grant` and `inputs` (`desktop/electron/allowlist.cjs`,
  `GRAPH_BODIES`); the sidecar itself accepts `graph_path` from any client that holds the bearer token (ADR-0019 keeps it "for
  other clients"). The token is printed once on the sidecar's stdout, parsed by main and never given to the renderer
  (`desktop/electron/main.cjs`, `preload.cjs`).
- `main.cjs` starts the sidecar with `spawn(binary, args, {stdio})` and no `env` option, so the sidecar inherits main's
  whole environment. An adapter child, in contrast, gets only the variables its node names in `environment_refs` plus a fixed
  adapter-owned set (`internal/agent/*/env.go`; the Codex adapter resolves only `environment_refs`).
- `Detect` probes (`--version`, `--help`, and for Codex also `exec --help`) run with a fixed environment, no `PATH`, and, for
  the `cliproc` adapters, in a private `HOME`; each probe is bounded to 10 s (`internal/agent/cliproc/detect.go`,
  `internal/agent/codex/adapter.go`). `agent.Executor` also calls `Detect` before every node execution, so a failing adapter
  already fails the node. For a loop Agent node the loop preflight (`preflightLoops` -> `PreflightNode` ->
  `Detect`, `internal/runtime/loop.go`, `internal/agent/executor.go`) runs before `run_started`, node after node; for another
  Agent node `Detect` runs at execution, after `run_started`, so a run exists.
- Cancellation of a served run exists only through server shutdown (stdin closes; ADR-0019). The API has no per-run cancel
  route (`internal/api/server.go` registers none; the domain does define the reason `user_cancel`); the F3.4 spec lists the
  API `user_cancel` wiring as open (divergence #190).
- `POST /runs` starts the run in a goroutine under the server's base context and returns when the client goes away
  (`startRun`, `internal/api/server.go`), so an abandoned request does not stop a run that has begun.
- `--redact-env` values are matched as raw text only (`internal/runtime/redaction_set.go`); only F3.8 resolved secrets also
  get hex, percent and Base64 forms (`secrets.Forms`). Shell and `test_command` nodes can read any variable named in their
  `env_allowlist` (`internal/shell/executor.go`, `internal/gate/test_command.go`).
- Capability rows carry only `id`, `kind`, `status`, `version` and `reason` (`internal/capability/capability.go`).
- Workspace scheduling of Agent nodes that share a checkout is per run (`internal/runtime/scheduler.go`, `workspace.go`).
  Nothing guards two different runs of one server against the same workspace.
- Graph grants are held in the sidecar's memory (`internal/api/docs.go`); a restart drops them.

## Owner decisions (issue #283, taken 2026-12-03 by the owner's decision-maker)

| ID | Accepted | Effect |
| --- | --- | --- |
| D1 | A: Settings -> Agents path chooser | Electron main stores, per adapter, an absolute binary path, an enabled-for-runs flag and (OpenCode) a model in `agents.json`. At sidecar start main passes `serve --adapter <id> --<id>-bin PATH` for enabled adapters. The path comes only from a native dialog in main. `AGENTPLANE_CODEX_BIN` stays one release as an input to detection only. |
| D2 | A: provider keys come from the environment the app inherited | `serve` redacts a fixed per-adapter list of provider variable names (every adapter of the table) and applies the ADR-0058 rule at `POST /runs`; the UI shows set/unset per name, never values. |
| D3 | A: this ADR | `serve` registers only adapters named at process start; no API route reads or writes adapter configuration. |
| D4 | A with a slice split | For v1 the workspace stays in the graph file. The slice that removes the hand-filled workspace waits for F2.13 and #210 (F2.14d). |
| D5 | A | New run shows a per-Agent-node summary and needs an explicit Start. |

## Decision

1. **Registration at process start (D3).** `agentplane serve` accepts a repeatable `--adapter <id>` and, per adapter,
   `--<id>-bin ABSOLUTE_PATH`, plus the adapter's option flag (today `--opencode-model PROVIDER/MODEL`). The adapters come
   from the same table as `run` (`installedAdapters()`); the same row builds the same adapter with the same Git guard
   (`adapterRow.runAdapter`). Validation is the one `run` has (`adapterFlags.validate`): an unknown or repeated adapter, a
   selected adapter without an absolute binary, a missing or malformed option value are usage errors (exit 2) and the
   sidecar does not start. `serveExecutor` then builds `agent.Executor{Adapters, Remedy}` from the selected adapters, as `run`
   does. One rule differs from `run` and keeps ADR-0025: `--<id>-bin` without `--adapter <id>` is accepted in `serve` and is
   detection only; the adapter is not registered. The set of adapters is fixed for the life of the process. No flag, route,
   environment variable or file read at request time adds, removes or changes one.
2. **No adapter configuration through the API.** No route reads or writes adapter paths, enablement, options or the
   environment. The capability routes stay as ADR-0025 defined them (no path, no value in the report). Electron's allowlist
   does not grow for configuration.
3. **Trust boundary of `serve`.** After this ADR a client that holds the bearer token can start an Agent run, and an Agent
   node can write files in the workspace its graph names with the permissions of ADR-0051 to ADR-0057. The token stays in
   Electron main (it is not given to the renderer, logged or placed in a URL; ADR-0019). The bearer token is the unit of
   authority on the raw API. A token holder can already register a grant for any absolute `.yaml` path (`POST /graphs/grants`)
   and run any graph, including Shell nodes that run arbitrary commands, so refusing `graph_path` would not narrow what a
   token holder can do; `graph_path` stays as ADR-0019 and ADR-0021 decision 9 define it, and no behaviour depends on which
   adapters are registered. The renderer is narrowed only by Electron main's route and body allowlists, which this ADR does
   not widen. A grant fixes which file runs, not its content: the renderer can rewrite a granted file through `PUT
   /graphs/save`, so a compromised renderer can start an Agent node with any registered adapter, workspace and
   `environment_refs`. It cannot choose an Agent executable, add an adapter, or read an environment value. The D5 summary is
   informed consent for an honest UI, not a control against a compromised renderer.
4. **Process environment.** The sidecar inherits main's full environment; that is accepted because the sidecar is the
   user's own engine and the engine already reads `--redact-env` names from it. An adapter child never inherits it: it gets
   only the names in its node's `environment_refs` and the adapter's fixed variables. Detection and version probes run with
   a fixed environment and a private `HOME` and never receive a provider key. A variable's value never appears in argv (binary
   paths and the OpenCode model may). A key changed after the sidecar started is not seen by it: the environment is read at
   process start, so a changed key applies only after a restart (decision 7). No login shell is spawned to read keys.
5. **Redaction (D2).**
   1. Each `adapterRow` gains a field `providerEnv`: the authentication variable(s) the adapter's ADR names (table below). It
      is the single source of truth, in Go; the desktop learns the names from the engine (item 4) and keeps no copy. At start
      `serve` adds to its redaction set every name of every row of the table that is **set** in the environment, whether or
      not that adapter is registered: D2 asks for every name any configured adapter may need, and Shell and `test_command`
      nodes can read any variable through `env_allowlist`. An unset name is skipped (`--redact-env` refuses an unset name, and
      an unset name delivers nothing).
   2. `POST /runs` applies the ADR-0058 rule: when a **set** variable is named in any Agent node's `environment_refs` and
      is not in the redaction set, the request is refused with 422 and a message listing the missing names, sorted, never a
      value; no run is created and nothing is written to the store. The names that are not provider names come from the user's
      list of redacted variables: the existing "names to redact" list of `recording.json` (`redactEnv`), promoted in the
      desktop to a general redacted-variables list that no longer depends on "Record run values". Its entries reach `serve` as
      `--redact-env NAME` for every name that is set (main already does this regardless of the recording switch,
      `serveFlags`). The same check covers a Shell and a `test_command` `env_allowlist` name that is a `providerEnv` name; under
      item 1 such a name is always already in the redaction set, so it adds no refusal, and F2.14a tests that the value is
      masked in the trace. The 422 is not extended to other Shell names: that would break existing Shell graphs, and ADR-0058
      is about Agent nodes.
   3. **What redaction does and does not do.** A redacted value is masked where it appears as raw text. Hex, percent and
      Base64 forms of a key printed by a node are not masked, because those forms exist only on the F3.8 resolved-secret path
      (`secrets.Forms`, ADR-0029 decision 4), and feeding environment values into it needs a new runtime option and its own
      bound diagnostics, which is the F3.9 design space (ADR-0058, Alternative A). So F2.14-AC4 promises the raw value, best
      effort, as ADR-0029 decision 4 describes redaction: never a guarantee. A Shell node that sends a key over the network is
      not prevented: there is no sandbox before F3.9.
   4. **How the desktop learns the names.** Agent rows of the capability report (`agent_adapter`, and `agent_cli` rows whose id
      is an adapter of the table) gain a names-only field `env_names`: the sorted `providerEnv` list, `[]` for an adapter without
      fixed names. It is additive within version 1 (ADR-0025 amendment). Electron main computes set or unset per name from its
      own `process.env`, which the sidecar inherited, and the renderer receives only the name and a boolean; no value crosses
      the bridge. The UI shows, per name of these lists and of the user's list, only `set` or `unset`.
   5. `providerEnv` per adapter, verified against the adapter ADRs and code (`environment_refs` is the only delivery path in
      each; the adapters accept any non-reserved name there, so the list names what the ADR documents, not a limit):

      | Adapter | `providerEnv` | Source |
      | --- | --- | --- |
      | `claude` | `ANTHROPIC_API_KEY` | ADR-0051 D6, `claudecode/env.go` |
      | `cursor-agent` | `CURSOR_API_KEY` | ADR-0053 |
      | `gemini` | `GEMINI_API_KEY` | ADR-0054 D3 |
      | `grok` | `XAI_API_KEY` | ADR-0055 |
      | `copilot` | `COPILOT_GITHUB_TOKEN`, `GH_TOKEN` | ADR-0056 D2, `copilot/env.go` |
      | `codex` | none fixed | ADR-0010: Codex receives only the names its node lists; graphs commonly list `HOME` or `CODEX_HOME` (ADR-0058) |
      | `opencode` | none fixed; provider-dependent, so user-listed | ADR-0057 D4 |

      Two names of the owner's proposal are **not** in the table because no adapter ADR documents them: `GOOGLE_API_KEY` and
      `GITHUB_TOKEN` (ADR-0054 documents only `GEMINI_API_KEY`, Vertex AI is out of v1; ADR-0056 names only
      `COPILOT_GITHUB_TOKEN` and `GH_TOKEN`), and `OPENAI_API_KEY` for Codex (no Codex document names it). A node that lists such
      a name still works: it is a set `environment_refs` name, so rule 2 asks the user to add it to the redacted-variables
      list. Extending a row means amending that adapter's ADR and the row together.
   6. Known trade-off (ADR-0058): a graph that names `HOME` or `PATH` needs them in the redacted-variables list, and redacting
      `HOME` masks every path below it in events and results (byte-substring redaction), which hurts the readability of Codex
      traces. ADR-0058 left a `HOME`/`PATH` exemption to F3.9; this ADR does not change that.
6. **What the UI may do, and what it may not.** The renderer may: open the native path chooser for an adapter (main shows the
   dialog); clear an adapter's path; toggle an adapter's enabled flag; set the OpenCode model; list and edit the names to
   redact; see set/unset per name; confirm Start; cancel a run (decision 10, after F3.4b); request a sidecar restart (decision 7). It may
   not: send a binary path or any environment value across the bridge (no bridge call accepts a path string); change adapters
   on a running sidecar; decide a run or node state; retry, schedule or re-run (ADR-0019: the UI observes and steers only);
   start a graph by path. `agents.json` has its own rules, not "like `recording.json`" (whose `load` ignores unknown keys): a `version` of 1; known keys
   only at every level (`version`, `adapters`; per adapter `path`, `enabled`, `model`), and an unknown key rejects the whole file;
   adapter ids match `^[a-z][a-z0-9-]{0,31}$`; `path` is an absolute path by the rule of `capabilities.cjs`, without a NUL, at
   most 4096 characters; `enabled` is a boolean; `model` is a string of at most 128 characters in the OpenCode
   `PROVIDER/MODEL` pattern; the file is at most 64 KiB; it is written with mode 0600 through a temporary file and a rename;
   a missing, unreadable or invalid file means nothing is configured and every adapter disabled.
7. **Restart (D1, risk 7).** Adapter changes apply at the next sidecar start. The UI says that a restart is needed and
   refuses to restart while any run is active, because a restart cancels active runs (stdin closes; ADR-0019). A restart
   drops the in-memory graph grants (ADR-0021) and the capability report; the desktop re-opens the graphs it holds and
   re-checks capabilities.
8. **Cross-run workspace guard.** The scheduler serializes shared-checkout Agent nodes within one run only. `POST /runs` is
   refused with 409 while another active run of this server holds a shared-mode Agent node (`isolation` absent or `none`) on a
   conflicting workspace, naming the conflicting run. The key of a workspace is its symlink-resolved root, its Git top level and
   its absolute Git directory. Two workspaces conflict when the resolved roots are equal or one contains the other, or when
   they share a worktree or a Git directory (compare `workspaceConflict`, `internal/runtime/workspace.go`). That function treats
   an unknown identity as conflicting with everything; the guard does not: an identity that cannot be resolved (not a Git
   repository, unreadable) conflicts only when the resolved roots (or, if the root itself cannot be resolved, the cleaned
   absolute paths) are equal or nested. The check and the registration of the new run's workspaces are one atomic step under
   the server's mutex, and they are released when the run ends. A node with `isolation: worktree` is exempt (valid only for
   enrolled loop Agent nodes, ADR-0024), but an isolated run may still report `source_workspace_changed` when a shared-mode
   run edits its source checkout. The guard is a start-time check inside one sidecar, not a lock between processes; two
   sidecars or a CLI run on the same folder are not seen.
9. **Detect at Start (risk 6).** Before it creates the run, `POST /runs` runs `Detect` for every adapter the graph's Agent
   nodes name, concurrently, under the request's context. An adapter that is not registered (not configured, or configured
   but not enabled), or whose `Detect` fails or reports unavailable, refuses the request with 422 and the adapter's remedy
   text; no run directory, no event and no store write exist afterwards (F2.14-AC3). `startRun` passes the server's base
   context to the start function and returns when the client goes away, so F2.14a carries the request's context into this
   pre-run phase: a request cancelled before the run begins stops the probes and creates no run. The result is **not cached**
   across requests: a binary can be replaced or removed between runs. Within one request the Start-time result is reused by
   the loop preflight (`PreflightNode`) of the same request, so that preflight does not probe a second time; the executor's
   own `Detect` before each node execution stays as the second line and is not reused. The bound of the wait in `POST /runs` is
   therefore the Start check alone: two 10 s probes per `cliproc` adapter, three for Codex, so up to 20 s (30 s for Codex)
   plus the time to stop a probe, and, because the adapters are probed concurrently, the slowest adapter, not the sum. The UI
   shows "checking agents" while it waits. Only the remedy texts change: the `serve` remedy for an adapter that is not
   registered names the desktop step (Settings -> Agents, then restart) instead of the CLI command.
10. **Cancel.** The desktop's cancel needs a per-run cancel route, which the API lacks. This ADR does not define it: it is
    F3.4's API `user_cancel` wiring (F3.4 spec: a cancel arriving over the loopback API is persisted before it is acted on;
    divergence #190), delivered as slice F3.4b with its own amendment of ADR-0019's route list and of the Electron allowlist.
    F2.14c depends on F3.4b; F2.14-AC5 (UI) and F2.14-AC8 cannot be met before it. F2.14a proves AC5 through the cancellation
    `serve` has today: closing its stdin cancels a served Agent run, whose process tree ends within the bounded shutdown
    (ADR-0019, ADR-0059).
11. **Windows (risk 8).** All six `cliproc` adapters and Codex fail closed outside Darwin and Linux with `unsupported_platform`
    (`cliproc.Detector.binaryState`, `codex.Adapter.Detect`), so on Windows an Agent run is refused at Start by decision 9.
    The Settings -> Agents rows show the existing `unsupported_platform` status and the chooser cannot enable an adapter there;
    the text must say that agents run on macOS and Linux only (until F3.4a). The current wording of the desktop rows ("Running
    agent nodes from the desktop is not available in this version; use agentplane run.", `desktop/src/i18n/en.ts`) is replaced
    by F2.14b.
12. **The "unverified" badge (risk 9).** While an adapter's AC10 (real-CLI smoke) is open in `docs/roadmap/features.yaml`, New run
    shows an "unverified with the real CLI" badge for it (D5). The badge is derived from registry data (the adapter's AC10 status
    in `features.yaml`, today open for `claude` F1.2b, `gemini` F1.2c, `cursor-agent` F1.2d, `grok` F1.2e, `copilot` F1.2f and
    `opencode` F1.2g) and never hard-coded in the renderer. **The generator does not exist yet:** `scripts/roadmapcheck` has only
    `-write` and `-export` (the dashboard JSON), and the registry has no field that links an adapter id to its AC10. F2.14c adds
    both (a registry field or a naming rule, and a build step), decided in that slice. The exemption is explicit: Codex has no
    open AC10 association because its real-CLI smoke is recorded under F1.2, so its registry association says "verified" instead of
    naming an AC10. A test fails when an adapter row of the table has neither an AC10 association nor that explicit "verified"
    marker. When an adapter's AC10 is met the badge disappears with the registry change.
13. **No default enablement.** No adapter is enabled by default; no binary is looked up on `PATH` and executed
    (ADR-0025). `AGENTPLANE_CODEX_BIN` remains for one release as an input to detection only (D1): main passes `--codex-bin`
    without `--adapter codex` for it, so the capability row still works; it never makes Codex run. A path stored in `agents.json`
    wins over it.

## Alternatives considered

### Alternative B (owner decision D3): allow the API to set adapter binaries at runtime

Rejected by D3. Any token holder could point the engine at an arbitrary executable and then run it; the renderer-never-sends-a-path
rule (ADR-0021) would need an exception.

### Environment variables per adapter instead of a chooser (D1 option B)

Rejected by D1. A macOS GUI app inherits a short environment, so it is the more fragile route (ADR-0025 notes the `PATH`
problem), and it keeps hand configuration.

### OS keychain first, or a key field stored by the app (D2 options B and C)

Rejected by D2 for v1. The keychain is F3.9 (execution policy and secret providers); a stored key would put a secret in the
desktop's config file. The accepted route reads only the environment the app inherited.

### Cache Detect per sidecar session

Pros: no wait at the second Start. Cons: a stale "available" after the binary is replaced or removed; the executor probes again
before each node anyway. Rejected; the cost is bounded (decision 9) and visible.

### Register adapters lazily from the graph

Rejected: the graph would then choose which executable runs. The graph names an adapter id; the user's start-time configuration
names the executable.

## Consequences

### Positive

- The six CLI adapters become usable from the desktop with the same contract and evidence as the CLI, with no environment
  variable and no hand-edited file.
- The sidecar's adapter set is fixed for its life, and no API route can change it.
- ADR-0058 holds for `serve`; the provider lists live in one place.

### Negative / trade-offs

- A token holder can start Agent runs (decision 3); a compromised renderer can rewrite a granted graph and start an Agent node
  with any registered adapter, workspace and `environment_refs`.
- Redaction is raw-text and best effort; a Shell node can still send a key over the network (decision 5.3).
- A restart is needed to change an adapter or a key, and it cancels active runs, so the UI refuses it while runs are active.
- Redacting `HOME` for Codex graphs masks paths in traces (ADR-0058).
- `POST /runs` can wait up to 20 s (30 s for Codex) on a broken adapter.
- A new refusal status (409 workspace in use) and an additive `env_names` capability field widen the documented API.
- The desktop cannot cancel a run until F3.4b delivers the route.
- Real-CLI behaviour of the six adapters is still unverified (their AC10 smokes are open); this ADR does not change that, and
  F2.14 is not done until at least one adapter's smoke passes through the desktop path.

## Compatibility and migration

Graph schema, event schema and store format are unchanged. `serve` flags are additive; without `--adapter` the sidecar behaves as
today except for the remedy text. Existing graphs run unchanged from the desktop. `POST /runs` gains the 409 and the 422 refusals above; agent capability rows gain the additive `env_names` field. The desktop gains `agents.json` in the user data directory; a missing or invalid file
means nothing is configured.

## Validation

Planned with the slices of F2.14 (all against a fake adapter CLI; no real provider):

- Go (F2.14a): `serve --adapter` with and without a binary, a relative path, an unknown id, a duplicate id and a missing
  OpenCode model; `--<id>-bin` alone stays detection only; an Agent graph served end to end with the same event types and
  `node_evidence` as a CLI run; 422 with sorted missing names and no value, no run directory; `providerEnv` names set and unset;
  422 with the remedy for an unregistered and for an undetectable adapter and no run directory; 409 for a second shared-mode run
  on one workspace and none for `isolation: worktree`; closing stdin ends a served Agent run's process tree; a Shell node naming a `providerEnv` name has the value masked; a request cancelled during Detect creates no run; `internal/archtest` keeps
  the adapters independent.
- Electron (F2.14b): `agents.json` validation by the rules of decision 6 (unknown key rejects the file); no bridge call accepts a path or value; restart
  refused while runs are active.
- Desktop and e2e (F2.14c): the D5 summary, the badge from registry data, configure -> run -> observe -> cancel against a fake CLI (cancel needs F3.4b).
