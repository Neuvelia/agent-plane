# Electron boundary guidance

The root `AGENTS.md` applies here. This file adds rules for
`desktop/electron/` source. Read `desktop/README.md` and the active feature
spec before changing an IPC or API boundary.

## Find the owner

| Concern | Start here |
| --- | --- |
| Sidecar lifecycle, token, API forwarding, SSE and window setup | `main.cjs` |
| One app per user-data directory and what a second start does (F2.5 requirement 10) | `singleInstance.cjs` (claimed at the top of `main.cjs`) |
| Sidecar binary: checkout (`TARMIND_BIN`, `bin/`) or packaged (resources only, version must equal the app's; REL1 requirements 6 and 7) | `sidecar.cjs` |
| Whether the engine is running, starting or stopped, and ending its process (F2.5 requirement 11) | `engineState.cjs` |
| Exact renderer request routes | `allowlist.cjs` |
| The narrow `window.tarmind` bridge and subscriptions | `preload.cjs` |
| Native graph dialogs, grant registration and revocation | `graphs.cjs` |
| Unsaved graph edits on close, quit and reload: the question, Save, Discard (F2.1) | `leaveGuard.cjs` (wired in `main.cjs`, `setUnsaved` and `onSaveBeforeLeave` in `preload.cjs`; renderer half in `desktop/src/editor/useGraphDocument.ts`) |
| Recent graph paths held in main-process user data | `recents.cjs` |
| Repository list (`repositories.json`), its registration with the sidecar and the id-only bridge (F2.13) | `repositories.cjs` |
| Runtime window and dock icon paths per platform (assets in `desktop/build/`) | `appIcon.cjs` |
| "Record run values", "Record file diffs", "Keep full Shell logs" and "Make runs resumable" preferences and `serve` flags (ADR-0023, ADR-0071, ADR-0074, ADR-0097) | `recording.cjs` |
| Whether a stream the engine ended with `error` is lost or finished (`resume_stopped`, F3.3a) | `streamEnd.cjs` |
| "Default max concurrency" (F2.5i): `execution.json`, the logical-core bound, the `--max-concurrency` argument and the save through the restart gate | `execution.cjs` |
| Stored artifact read for the renderer (`ap:readArtifact`, F3.5): ids validated, own `Range`, 1 MiB cap | `artifacts.cjs` |
| Run export to a file (`ap:exportRun`, F3.7c, ADR-0100): ids validated, the native save dialog, atomic 0600 write, run store refused | `runExport.cjs` |
| Links to the providers' billing pages (`ap:openBillingPage`, F3.10b, ADR-0108): the closed address table and the only `shell.openExternal` | `billing.cjs` |
| Which agent program paths count as absolute (Go's rule, also on Windows) | `absolutePath.cjs` |
| `agents.json` load/validate/save and the engine's adapter table (`adapters --json`) (F2.14) | `agents.cjs` |
| Provider catalogue names stripped when the table read fails (F2.14, pinned by a Go test) | `knownProviderEnv.json` |
| Settings, Agents state: rows, dialog choice, model, extra names, `{name, set}` (F2.14) | `agentSettings.cjs` |
| "Connect" a found agent: the stat-only PATH search and the confirmation's options and texts (ADR-0088) | `findAgent.cjs` |
| Sidecar adapter flags, environment and `--redact-env`, exit-2 fallback, restart gate (ADR-0060, ADR-0062) | `agentSidecar.cjs` |
| Missing agent environment names read from the login shell (F2.14a, ADR-0080) | `loginShell.cjs` |
| Renderer bridge types and API wrappers | `desktop/src/types.ts`, `desktop/src/api.ts`, `desktop/src/editor/api.ts` |
| Go API routes, grant checks and run decisions | `internal/api/AGENTS.md` |

## Preserve these contracts

- The single-instance claim stays first in `main.cjs`, followed at once by
  `return`: nothing that reads or writes user data, spawns or shows anything may
  run before it. A refused lock ends the start unless, on Linux, Chromium's
  `SingletonLock` shows that nobody holds it; in doubt it is held, and a
  directory this account cannot look into gets an error box and exit 1. Use `app.exit`, not `app.quit`, which lets the script and
  `ready` go on. Ignore what the second start passes. Never open a blocking
  dialog in main (`showErrorBox`, `show...Sync`) or otherwise block it: on Linux
  a second start waits about 20 s, then kills the app that did not answer. Do
  not release the lock during shutdown: a start made then waits and takes over,
  and an earlier release would let two apps open one Chromium profile.
- A packaged app refuses to start when the environment asks for no sandbox
  (`sandboxRefusal.cjs`, ADR-0098). Only the spellchecker rule and the single
  instance claim run before that check.

- Electron main owns the `tarmind serve` process and its loopback port and
  bearer token. The renderer uses the preload bridge; do not expose the token,
  sidecar address, Node APIs or a general network/filesystem primitive to it.
  Keep `contextIsolation`, the renderer sandbox, navigation/window blocking and
  the `desktop/index.html` CSP aligned with this boundary. Do not forward
  sidecar stderr or graph content to logs.
- `ap:request` must pass only exact method/path pairs from `allowlist.cjs`.
  Keep `/graphs/grants` and its revocation route inaccessible through generic
  renderer requests; adding an API route must not make it reachable by prefix.
  SSE uses separate `ap:subscribe`/`ap:unsubscribe` IPC and main-process
  authenticated `fetch`, since `EventSource` cannot set the bearer header.
  Abort subscriptions on unsubscribe, renderer navigation and app shutdown;
  pass stream endings to the renderer without inventing run/node state.
- Open/new graph file choices occur in main through native dialogs. Main
  registers the chosen path with the sidecar and returns only an opaque handle
  (main maps it to the engine's grant and translates the `grant` and
  `graph_grant` body keys), label and existence flag to the renderer. A recent item is reopened from
  main's stored path with a fresh grant; the recent list exposes only ids and
  labels. `touchRecent` accepts only handles main issued; `closeGraph` requests
  revocation and reports whether it succeeded. Recents are a convenience:
  read/write failure must not block editing.
- The repository list (F2.13, ADR-0063) obeys the same rule for folders: a path
  comes only from main's native folder dialog or from main's own
  `repositories.json` (version 1, 0600, atomic write; the only durable copy).
  The renderer addresses entries by id and receives `{id, label, status, path}`
  where `path` is the engine's canonical root as display text, plus, for a
  typed refusal, the engine message and, for `not_repository_root` only, the
  root's base name (`rootLabel`), each dropped when it holds a path separator;
  no bridge method
  or IPC handler takes a path, and `POST /repositories/grants` and
  `DELETE /repositories/grants/{grant}` are main-only, never on the allowlist.
  Main registers every stored entry again, in file order, after each sidecar
  start; an entry is `unknown` until the engine answers and never `ready`
  without an answer. Grants are held in memory only. `rootOf(id)` is for main
  (F2.14) and is not exposed. Paths do not go to logs.
- New run chooses its graph with `openGraph()` and holds only the grant;
  there is no bridge call that returns a path. `isBodyAllowed` (in
  `allowlist.cjs`) forwards `POST /runs` and `POST /graphs/validate` only with
  the body keys `graph_grant`, `inputs`, `max_concurrency` (the per-run,
  lower-only bound of ADR-0064; the engine checks the value), `graph_version` (the
  version of the graph on screen, ADR-0021) and `grant`, `text`; `POST /graphs/permissions` takes `grant`
  only (F3.9c: no `text`, `path` or `policy_mode`); keep it a key
  allow-list, since the Go decoder matches JSON keys case-insensitively.
  `POST /runs/{id}/cancel` (ADR-0079) has an empty key list: it is forwarded
  only when the renderer sent no body at all (`{}` and `null` are refused),
  so the client chooses nothing about a cancel. No other cancel, signal or
  action path is on the allowlist. The Go
  API still accepts `graph_path`/`path` for non-renderer clients (tests,
  scripts), so do not remove them from it. Keep graph-document writes
  grant-only; the Go API owns path checks, conflict detection and atomic save. Electron main and
  preload do not implement graph validation, scheduling, retry or run-state
  reduction; the renderer derives run state from events.
- "Record run values" is a main-process preference in user data
  (`recording.json`, 0600), off by default and read when the sidecar starts;
  a change applies at the next start, never to the running sidecar (whose
  grants and runs would be lost). Main validates the shape strictly (a
  boolean and at most 16 plain variable names) and passes `--redact-env`
  only for names set in its environment, plus `--record-values` only when
  enabled and no configured name is unset, so `serve` always starts.
  "Record file diffs" (ADR-0071) is a second boolean `diffs` in the same file
  (absent reads as off) and adds `--record-diffs` under the same rule. The
  renderer gets the preference, whether this session records values and diffs
  and the unset names, never environment values; it uses the dedicated
  `ap:recordingSettings`/`ap:setRecordingSettings` IPC, not `ap:request`.
  "Keep full Shell logs" (ADR-0074, F3.5) is a third boolean `shellLogs`
  (absent reads as off) and adds `--keep-shell-logs` under the same rule.
- A stored artifact (F3.5, ADR-0074) is read through `ap:readArtifact(runId,
  artifactId)`, never `ap:request`: main checks the run id against the
  allowlist `ID` pattern (at most 128 characters) and the artifact id against
  `^sha256-[0-9a-f]{64}$`, builds the route, sends its own token and
  `Range: bytes=0-1048575`, reads at most 1 MiB of the body whatever the engine
  sends and returns it as text with `{state, status, truncated}`. It takes no
  path, header or range from the renderer; the content route stays off the
  generic allowlist.
- Run export (F3.7c, ADR-0100) goes through `ap:exportRun(runId, format)`,
  never `ap:request`: main checks the run id (allowlist `ID`, at most 128
  characters) and `json|csv`, reads `GET /runs/{id}/export` with its own token,
  then opens the save dialog (default name `run-<runId>.<format>`) and writes
  the engine's bytes through a temporary file (0600) and a rename, refusing a
  target inside the run store by directory identity. The renderer passes no
  path and gets back only the file's base name, or a message without a path.
- A provider's billing page (F3.10b, ADR-0108) opens in the system browser through
  `ap:openBillingPage(provider)`: an ID of the closed table in `billing.cjs`; any
  other value opens nothing. It is the only use of `shell.openExternal`. Never
  accept an address, or add one from a setting, graph, run or engine answer.
  Window opening and navigation stay blocked. Main requests none of the addresses.
- Agent adapters (F2.14, ADR-0060, ADR-0062). `agents.json` in user data is
  `{"version":1,"adapters":{"<id>":{"path","model","env"}}}`: `path` absolute
  (Go's rule), no NUL, at most 4096 characters; `model` only on a row with an
  option (OpenCode); `env` at most 16 names of the recording rule; at most
  64 KiB, mode 0600, temp file and rename. Any unknown key, wrong type, invalid
  entry or id outside the engine's table ignores the whole file (nothing
  configured, `ignored` in the view). It never holds an environment value. The
  adapter table comes from `tarmind adapters --json` before each start; the
  desktop keeps no copy of the table. Its only copy of names is
  `knownProviderEnv.json`, the provider catalogue's names, pinned to the engine
  by `cmd/tarmind/knownproviderenv_test.go` and used only when that read
  fails: the sidecar then starts with no adapter and without every one of those
  names, never with main's environment unchanged. The sidecar gets an explicit environment: main's minus
  every provider-catalogue name, plus the set agent environment names (provider
  plus extra names) of configured adapters; extra names are never removed.
  Each set agent name is passed once as `--redact-env`, deduplicated with the
  recording list, whose names are checked against the sidecar's environment.
  A binary path enters only from main's file dialog, or from main's stat-only
  PATH search confirmed by the person in a native dialog (`ap:connectFoundAgent`,
  ADR-0088, Cancel is the default); the bridge carries ids,
  base names, names, the model and `{name, set}` pairs (plus a login shell
  `reason` code), never a path or value.
  Agent environment names of configured adapters that main's environment
  lacks are asked of the login shell (F2.14a, ADR-0080, `loginShell.cjs`):
  `$SHELL -l -i -c` with argv only, stdin ignored, its own process group
  killed after 5 s, only the asked names printed between random markers,
  at most once per name per app run and not at all when every name is set.
  Main's value wins; a shell value enters the sidecar's environment only for
  a name of an adapter that start configures, and is redacted like main's.
  A change saved while the engine is stopped is only saved, for the next start
  (F2.5 requirement 11). Otherwise a saved change restarts the sidecar at once only when `GET /runs` shows no
  `running` run; otherwise it is `pending` until `restartEngine`, which is
  refused while runs are active or unknown, or while a `POST /runs` sent
  through `ap:request` is unanswered; while a restart is pending, main answers
  a new `POST /runs` with 409 `engine_restarting` without sending it, so a
  restart never cancels a run started during its check. A restart drops engine
  grants and SSE streams; repositories and the files of open graphs are
  registered again (`graphs.cjs` `registerAll`; the renderer's handle stays,
  ADR-0021 amendment of 2026-12-28). Each open graph has 5 s, all at once; a
  grant that arrives later, for another path or for a replaced page is revoked,
  never stored. When `serve` exits 2 before
  its announcement, main starts it again without one adapter at a time (rows
  with an option first), then without any, and marks the dropped rows
  `invalid`; it does not read `serve`'s stderr.
- "Default max concurrency" (F2.5i, ADR-0064 amendment of 2026-12-20) is
  `execution.json` in user data: `{"version":1,"maxConcurrency":N}`, N an
  integer of at least 1, mode 0600, temp file and rename, written only by
  `ap:setMaxConcurrency` after main checks an integer from 1 to the core bound
  (`os.availableParallelism()`, `os.cpus().length` only when that is absent;
  unknown when not a positive integer: nothing is saved or passed). A missing or
  invalid file passes no flag (serve's default 2, also on a one-core computer);
  a saved value above the bound passes the bound and is reported `clamped`,
  and the file is never rewritten on load. The value is read at each sidecar
  start and a save applies through the same restart gate as an Agents change
  (`restarted`, `pending` with the gate's reason, or `failed`); `pending` is
  derived from the file against the value the running sidecar was started
  with. Only a number crosses the bridge; the core count comes back in the
  `ap:executionSettings` view.
- Leaving with unsaved edits (F2.1 requirement 18). The renderer reports one
  boolean (`setUnsaved`) and nothing else about the draft; while it is set main
  stops the window's `close` and asks with an async native dialog (Cancel is
  default and Escape) without consulting the page, because Chromium gives up on
  `beforeunload` after about half a second unless a debugger is attached. A
  navigation to the shown page that starts while the bit is set is a reload:
  stop it (deferred; stopping inside `did-start-navigation` crashes Electron)
  and ask. The menu is not changed. `beforeunload`, registered only while
  unsaved, covers an edit whose bit has not arrived; never ask once an allowed
  navigation is under way. The bit is forgotten on `did-navigate` and
  `render-process-gone`, not on `did-start-navigation`, which a blocked link
  also fires. Only an answer to the save in progress counts. Act on an answer
  later than the handler's turn: Electron ignores a reload issued right after a
  cancelled unload. Discard destroys the window, or for a reload permits it
  until the page is replaced. Test a busy page without a debugger
  (`desktop/e2e/busy-page.cjs`); Playwright always attaches one.
- A stopped engine (F2.5 requirement 11). `engineState.cjs` turns child exits
  into one word for the renderer (`ap:engineState`, and `ap:engine` on each
  change): nothing about the exit, the binary or the environment crosses. A
  start or restart decides the state by how it ends, so the replaced or refused
  child never reads as `stopped`; only the current child counts otherwise, a
  failed first start says nothing (error box and quit) and `will-quit` closes
  the publisher. Every restart goes through `engineState.start`. Main restarts
  by itself only for a saved setting (above), never because the engine stopped,
  and not for a setting saved while it is stopped (`settingsGate` in
  `main.cjs`). The first start runs under `restartGate.firstStart`, so nothing
  restarts beside it. Only a restart is bounded by the 60 s announcement limit
  (`limitAnnounce`). `desktop/test/engine-main.test.ts` loads `main.cjs` with a
  fake Electron and engine; add wiring guards there.
  A child without a pid emits no `exit`: never wait for one. A request while
  there is no engine rejects without the launch error, which names the binary.
- Keep the sidecar's stdin connected for shutdown, end it and cancel streams
  only in `will-quit` (`before-quit` also runs for a quit that is then
  cancelled), and retain the bounded forced-kill fallback. Sidecar/API failures
  must remain visible as connection or request errors rather than a guessed
  execution outcome.

The contracts are in `docs/features/F2.5-live-map.md`,
`docs/features/F2.1-graph-canvas.md`,
`docs/adr/0019-local-run-store-and-loopback-api.md`, and
`docs/adr/0021-local-graph-document-api-and-write-trust.md`. F2.1 is being
delivered in slices: use current code and the active slice, not future canvas
requirements, when describing implemented behavior.

## Choose regression tests

- Generic route exposure, path escapes and refused path bodies: `desktop/test/allowlist.test.ts`.
- Graph dialogs, grants and revocation: `desktop/test/graphs-handlers.test.ts`; after an engine restart: `desktop/test/graphs-restart.test.ts`.
- Recent-list privacy, ordering and failure: `desktop/test/recents.test.ts`.
- Repository list, persistence, re-registration, id-only bridge: `desktop/test/repositories.test.ts`.
- Recording preference, validation and `serve` flags: `desktop/test/recording.test.tsx`.
- Artifact read handler (ids, own Range, 1 MiB cap, states): `desktop/test/artifact-read.test.ts`.
- Capability routes: `desktop/test/allowlist.test.ts`; absolute agent program paths:
  `desktop/test/absolute-path.test.ts`.
- `agents.json`, the adapter table and the agent bridge: `desktop/test/agents.test.ts`.
- PATH search, confirmation and `connectFoundAgent`: `desktop/test/connect-found-agent.test.ts`.
- Sidecar adapter flags, environment, redaction, fallback and restart: `desktop/test/sidecar-env.test.ts`.
- Single instance: `desktop/test/single-instance.test.ts` and `desktop/e2e/demo.cjs`.
- Login shell read, precedence, parsing, failures and the value-free view: `desktop/test/login-shell.test.ts`.
- `execution.json`, the core bound, the `--max-concurrency` argument and the save through the gate: `desktop/test/execution-settings.test.ts`.
- Stopped engine: `desktop/test/engine-state.test.ts` (main), `engine-notice.test.tsx` and `engine-gone.test.tsx` (renderer), `engineStops` in `desktop/e2e/demo.cjs`.
- Leaving with unsaved edits: `desktop/test/leave-guard.test.ts` (main), `desktop/test/unsaved-on-leave.test.tsx` and `unsaved-fields.test.tsx` (renderer), `desktop/e2e/demo.cjs` and `busy-page.cjs`.
- Real bridge, sidecar, API and editor path: `desktop/e2e/demo.cjs`.
- API auth, SSE and grant checks: `internal/api/server_test.go`,
  `internal/api/docs_test.go`.

Run the focused desktop tests first, then `npm run check` in `desktop/` and
repository `make check`. For a changed IPC, process or file boundary, also run
`make desktop-e2e` when the required browser/display is available. Update this
guide in the same PR when a named owner, bridge method or trust rule changes.
