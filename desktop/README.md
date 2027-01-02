# Tarmind desktop (Phase 2 vertical slice)

Electron shell and React renderer over the local `tarmind serve` sidecar
(F2.5, ADR-0019). The engine stays in Go; this app only observes and steers runs.

## Run it

```bash
make build                   # builds bin/tarmind (bin/tarmind.exe on Windows)
cd desktop && npm ci
npm start                    # builds the renderer and opens the app
```

Pick `.agents/graphs/demo-vertical.yaml` under **New run**, press **Validate**,
then **Run**. Two branches run concurrently, `flaky` is rejected by its Gate and
retried alone, then the graph stops at the `approve` human node until you press
**Approve** (or **Reject**). Runs are stored under the app's user-data directory
(`TARMIND_STORE_DIR` overrides it) and survive restarts.

Only one app runs per user-data directory (`electron/singleInstance.cjs`). Starting
it again brings the open window to the front and exits, so `npm start` does
nothing new while another copy on the same directory is open (on a Mac the
packaged app may share it). To run a second copy, give it its own directory:
`npx electron . --user-data-dir=/some/other/dir` after `npm run build`. A copy
that cannot answer for about 20 seconds is taken for hung and ended by the next
start (Linux): that includes one suspended with Ctrl-Z or stopped at a debugger
breakpoint.

## Platforms and the sidecar binary

Main resolves the sidecar in `electron/sidecar.cjs`: `TARMIND_BIN` if set,
otherwise `bin/tarmind` under the repository root (`bin/tarmind.exe` on
Windows, where `go build` appends `.exe`). `make build` uses `go env GOEXE`, so the
same target writes the right name on every platform; without `make`, run
`go build -o bin/tarmind.exe ./cmd/tarmind`. A missing binary stops startup
with an error naming the path that was tried and how to build it
(`test/sidecar.test.ts`).

Packaged app (REL1 first step, macOS arm64 `.dmg`, `make desktop-package`; see
the root README, "Install / run from a .dmg"): the repository default and
`TARMIND_BIN` hold only for a checkout (`npm start`). When `app.isPackaged`
is true, `locateSidecar` resolves only `<process.resourcesPath>/bin/tarmind`,
reads no environment variable and never falls back to `PATH`; before each start
`checkSidecarVersion` runs `tarmind version` (empty environment, 10 s bound)
and refuses an engine whose first output line is not exactly `app.getVersion()`
(`test/sidecar.test.ts`). "Version" today means `desktop/package.json`'s
`version` (`0.0.0` until the first release tag): `make desktop-package` stamps
the sidecar with it, the commit and the commit's date (`scripts/versionstamp`),
while `make build` leaves `0.0.0-dev`, so a packaged app refuses an engine from
a plain build. The package configuration is `electron-builder.cjs`
(`electron-builder` is a pinned development-only dependency, ADR-0030;
`test/package-config.test.ts`). It also sets Electron fuses: the packaged binary
is not a Node interpreter, takes no `NODE_OPTIONS` or `--inspect` switch and loads
code from `app.asar` only (ADR-0030). A packaged app also refuses to start when the
environment asks for no sandbox (`electron/sandboxRefusal.cjs`, ADR-0098,
`test/sandbox-refusal.test.ts`); a checkout is not affected.

Platforms:

| Platform | What was run |
| --- | --- |
| Linux | `npm run check` and `make desktop-e2e` under xvfb (also in CI) |
| macOS arm64 | the `.dmg` built, installed and started from the Dock (`docs/validation/REL1-macos-dmg.md`); the app built from a checkout (`docs/validation/F2.14-desktop-agents.md`); CI builds and starts the package |

Windows is not a supported platform: Agent nodes and `runs resume` do not work there, and no validation record covers a run on Windows.

Notes from one unattended run of the desktop checks on Windows 11 (Go 1.27, Node 24,
real window); they are not a validation record and not a support claim. `go build`
wrote `bin/tarmind.exe`, `npm ci` and `npm run check` passed, and `node e2e/demo.cjs`
ran to the end (two consecutive runs). `e2e/demo.cjs` is platform-aware: the engine
binary comes from `binaryName`, temporary paths from `os.tmpdir()`, and the
connection-lost step kills only the sidecar process that is a descendant of the
launched app, by PID (`ps` on Linux, a process table query on Windows). The demo
graph and the editor round trip name POSIX tools (`/usr/bin/printf`, `/bin/sh`) by
absolute path, which Windows does not have, so on win32 the script derives the same
graph in its temp directory with the shell commands replaced by the running `node`
binary; the structure, loop, Gate and human node are unchanged. Steps that need
Agent or command Gate processes (codex adapter, `/usr/bin/diff`) are not part of this
scenario. Not verified on Windows: the missing-binary dialog in a real window (covered
by the unit test). The Linux e2e still passes under `xvfb-run` after these changes.
Shutdown itself is portable: closing the sidecar's stdin ends it, and the 1.5 s
`kill()` fallback maps to `TerminateProcess`.

## Checks

```bash
npm run check                # tokens in sync, typecheck, unit tests, production build,
                             # Storybook build, bundle scan (no Storybook code, no remote URLs)
make desktop-e2e             # real Electron + real sidecar under xvfb
make desktop-stories         # every story in a real browser: axe a11y, no network
```

`make desktop-e2e` uses `xvfb-run` when it exists (Linux); on macOS and Windows it
opens a real window, so do not touch the app while it runs. `make desktop-stories`
installs Playwright's Chromium once (`npx playwright install chromium`); set
`AP_CHROMIUM=/path/to/chrome` to use a browser you already have. Playwright is a
pinned dev dependency used only by these two checks.

CI (`.github/workflows/ci.yml`): job `desktop` runs `npm run check`, then both
checks above (non-blocking) under xvfb with Node 24 on the `dist/` and
`storybook-static/` the check built; the story smoke only when `desktop/`,
`.agents/` or `.github/` changed. The smoke renders four stories at a time;
set `AP_STORIES_WORKERS=1` to render them one by one. It caches the npm cache, `~/.cache/electron`
and `~/.cache/ms-playwright`, and uploads the e2e screenshots (`e2e-shots`,
git-ignored) as an artifact on failure. Locally, pass `E2E_SHOTS=<dir>` to save them.

## Storybook (development only, F2.5a)

```bash
npm run storybook            # http://127.0.0.1:6006, loopback only, no telemetry
npm run build-storybook      # static build into storybook-static/ (git-ignored)
```

Open **UI / Workspace** for the full app with project filters, keyboard
tooltips, settings navigation, adapter checks and header alignment. The
wrapped editor uses a narrow frame. Connect uses a simulated response from
the in-memory bridge and never changes installed agents. To run just these
stories after building, use `AP_STORIES_FILTER=ui-workspace npm run stories:test`.

Stories live next to the code: `src/ui/*.stories.tsx` (primitives) and
`src/screens.stories.tsx` (whole screens in named states). Screen stories run the
real components, reducer and selectors over **recorded event streams**
(`test/fixtures/*.json`, produced by `tarmind run --json`); a story never builds
node or run state by hand. A decorator installs an in-memory `window.tarmind`
(`src/storybook/bridge.tsx`), so no sidecar or network is involved. The toolbar
switches theme (Dark/Light, F2.5c); a story can pin a theme
with `parameters.theme`. Viewport is Storybook's built-in toolbar. Storybook is
a dev dependency and is never part of the packaged app. `npm run stories:test`
renders every story in dark and light (`AP_STORIES_THEMES=dark` limits it)
and drives the profile menu with the keyboard and the pointer.

`make desktop-stories` (or `npm run stories:test` after a build) renders every
story. It waits for the story's render phase to reach `finished`, fails
a story whose play function threw (Storybook's `playFunctionThrewException`, read from
the preview channel), and waits for finite animations (a dialog's entrance, a fade)
before running axe, so the checked frame is the state the story ends in.

## Command palette (F2.5d)

Ctrl K (Cmd K on macOS) or the global bar's Search button opens the palette:
actions (New run Ctrl N, Open graph… Ctrl O, Review approvals Ctrl Shift A),
recent runs read from `GET /runs` when it opens, and screens (Home G I,
Settings Ctrl ,). Type `>` for actions only, `#` for runs by ID prefix; Tab cycles
those scopes, arrows move, Enter opens, Escape closes. The shortcuts also work
outside the palette (G I only when no text field has focus). Spec:
`docs/features/F2.5d-command-palette.md`; stories: `Screens/Command palette`.

## When the engine stops

If `tarmind serve` exits while the app is open, every screen shows "The engine
stopped." with a **Restart engine** button (F2.5 requirement 11); the app never
restarts it because it stopped. Runs that were active are then `interrupted`, and
those made resumable offer Resume. After a
restart, from here or from Settings, the app registers the files of open graphs
again, so unsaved changes can still be saved and New run keeps the chosen graph.
Only the same file comes back: when its path now leads elsewhere, the engine
refuses it or it does not answer within 5 seconds, that graph is no longer connected to its file. Its text stays on
screen, with a **Copy text** button to carry unsaved changes into the reopened
file. Text still in a step field is not part of that copy: it stays in the
field, and Open, New and Close ask before dropping it. A setting saved while
the engine is stopped is only saved; the next start uses it.

## Design system and texts (F2.5a)

- `src/design/tokens.json` is a copy of the Tarmind design system's `tokens.json`;
  `src/design/tokens.css` is generated from it (`npm run tokens`; `npm run check`
  fails if it is stale). `src/design/overrides.css` lists the few deliberate
  deviations (text colours that must reach 4.5:1 contrast).
- Geist and Geist Mono are bundled in `src/design/fonts/` (SIL OFL, licences next
  to the files); the CSP allows no remote font.
- The app is English only (ADR-0090). UI texts are in one typed catalogue,
  `src/i18n/en.ts`. Machine values (event types, node ids, paths, diagnostic codes
  and engine messages) are shown as received. Appearance is in the profile menu
  at the foot of the sidebar (F2.5c) and in Settings.
- Hover over a navigation icon or focus it with Tab to see its label.
  Projects searches repositories in run history. Pick one to open its runs.
  All projects clears both filters. Settings search filters section names.
  Each section opens its own page. Click the engine status to check local
  adapters. Expand an adapter to configure it or connect a detected CLI.
- Sidebar entries for Manage projects, Runners and Docs are intentionally greyed out
  and inert until those surfaces exist.

## Profile menu and light theme (F2.5c, ADR-0047)

- The local profile avatar at the foot of the sidebar opens the
  profile menu: Settings (`Ctrl ,`), Keyboard shortcuts (`Ctrl /`), Appearance (System, Light, Dark), Help and
  documentation (not available yet) and About. macOS shows and uses Cmd.
- `tokens.json` carries a `light` value for every colour token; `tokens.css`
  puts them under `:root[data-theme="light"]`. The choice is stored in the
  renderer's `localStorage` (`tarmind.theme`; absent = System, which follows
  the operating system live) and painted before the first render. Re-copying the
  upstream `tokens.json` must keep the light values.
- About reads `GET /capabilities` and `GET /runs`; Copy diagnostics copies only
  versions and the run count. All motion stops under reduced motion.

## Design rules

- **Node status is never guessed.** Everything on screen is a pure reduction of
  the event stream (`src/reducer.ts`). The map layout comes from the graph, the
  status from events; no component stores node state.
- **The renderer is sandboxed.** `contextIsolation` is on, `nodeIntegration` is
  off, the CSP allows only the bundle, and the sidecar port/token never leave
  the main process (`electron/main.cjs`). The preload exposes `request`,
  `subscribe` and the graph-file calls (`openGraph`, `newGraph`,
  `recentGraphs`, `openRecentGraph`, `touchRecent`, `closeGraph`), and the main
  process forwards only an exact list of routes (`electron/allowlist.cjs`):
  never `/graphs/grants`, which only main calls. Graph files for the editor and
  for New run are chosen in native dialogs in main (`electron/graphs.cjs`) and
  reach the renderer only as opaque grants and file names, never paths
  (ADR-0021). New run validates and starts with the grant; main refuses a
  `graph_path` or `path` in the body of `POST /runs` and `POST /graphs/validate`
  (the Go API still accepts them for non-renderer clients), and forwards only
  `grant` to `POST /graphs/permissions` (F3.9c). Recently opened
  graphs, including those chosen on New run, are kept by main in the user data
  directory (`electron/recents.cjs`).
- **Export a run (F3.7c, ADR-0100).** The run inspector's "Export…" button saves
  a finished run as export format v1, JSON or CSV, with the bytes of
  `tarmind runs export` ([format](../docs/reference/run-export.md)). A native
  save dialog chooses the file, written with mode 0600; a place inside the app's
  run store is refused. It is unavailable while the run is running.
- **Stop run (ADR-0079).** A running run offers "Stop run…" in the run inspector
  and on its Inbox item. It asks once, then sends `POST /runs/{id}/cancel`,
  which main forwards only without a body. A 202 shows "Stopping…"; the run
  ends cancelled (`user_cancel`) only when its events say so, and a refresh
  shows a stopping run from its `cancel_requested` event. Every other answer
  is shown by its `error.code`.
- **Recording run values is opt-in.** Settings has a "Record run values" switch,
  off by default (ADR-0023). Main keeps it in user data (`electron/recording.cjs`)
  and starts the sidecar with `--record-values` and `--redact-env NAME` for the
  listed variables; a change applies at the next app start. An unset listed
  variable keeps recording off for that session. The renderer reaches it only
  through `recordingSettings`/`setRecordingSettings` and never sees environment
  values.
- **Keeping full Shell logs is opt-in (F3.5, ADR-0074).** Settings -> Recording
  has a "Keep full Shell logs" switch, off by default, kept in the same file;
  main adds `--keep-shell-logs` under the same rule (only when no listed variable
  is unset) and the change applies at the next app start. The run inspector's
  Log tab of a Shell step lists the stored logs from `artifacts[]` of
  `GET /runs/{id}` with their state (`available`, `missing`, `corrupt`) and opens
  one through `readArtifact(runId, artifactId)`: main validates both ids, sends
  its own `Range` for the first MiB and returns at most 1 MiB as text
  (`electron/artifacts.cjs`); the content route is not on the generic allowlist.
- **Resume is opt-in (F3.3a, ADR-0097; Linux and macOS).** Settings ->
  Recording has "Make runs resumable", off by default. Main then starts the
  sidecar with `--resumable`, which stores every graph input and accepted step
  output in full, unredacted, and the launch settings in the run's folder under
  the app's data folder; the change applies at the next app start and stays off
  while a listed variable is unset. An interrupted run offers **Resume** in the
  Inbox and the run inspector when `GET /runs/{id}` says a resume can be
  attempted. Resume helps after a crash, a kill or a power loss: quitting
  Tarmind cancels its running runs, and a cancelled run cannot be resumed
  (ADR-0091). Refusals are explained by their code. Steps with an unknown result
  run again only after a confirmation, and the question is asked again when the
  engine's answer changed before it was confirmed; approvals are decided in the
  normal panel. A run started from another folder than the engine works in is
  resumed with `tarmind runs resume` and `--store-dir` set to the app's store:
  `runs` in its user-data directory (`~/.config/tarmind-desktop/runs` on Linux,
  `~/Library/Application Support/tarmind-desktop/runs` on macOS), or the
  directory that `TARMIND_STORE_DIR` names. `runs prune` never removes an
  interrupted run, so its unredacted values stay until someone deletes that
  run's folder.
- **Links to billing pages (F3.10b, ADR-0108).** Settings -> Agents has one
  button per provider that opens its billing page in the system browser. The
  addresses are a closed table in `electron/billing.cjs`; the renderer passes a
  provider ID and any other value opens nothing. Tarmind reads no balance, sends
  no key and makes no request for this. The xAI link opens its console.
- **First start (F2.11, ADR-0025, ADR-0087).** On first launch (no
  `tarmind.welcome.v1` in renderer `localStorage`) the app opens setup over the
  whole window, with no sidebar and no app shortcuts, and never shows it again
  once finished or skipped. Three steps: Welcome, Connect an agent (one row per
  agent from `GET /capabilities` and main's agent settings, with Connect or the
  install command to copy; the app runs no installer and opens no web page), and
  the first graph. The report is also under Settings, Agents and About.
  An agent program comes only from Settings, Agents, never from an environment
  variable (`electron/agentSettings.cjs`).
- **Agent adapters (F2.14 main slice, ADR-0060, ADR-0062).** Before each
  sidecar start main runs `tarmind adapters --json` (empty environment, 10 s,
  64 KiB) and reads `agents.json` from user data (`electron/agents.cjs`). For each
  adapter with a chosen binary it passes `serve --<id>-bin PATH` (plus
  `--opencode-model`), starts the sidecar with an explicit environment that lacks
  every provider-catalogue name except those a configured adapter needs, and
  passes `--redact-env` for each set agent environment name
  (`electron/agentSidecar.cjs`). A name main's own environment lacks is asked,
  once per app run, of the login shell (`$SHELL -l -i`, 5 s, only the needed
  names, between random markers; F2.14a, ADR-0080, `electron/loginShell.cjs`),
  so a key exported in `~/.zshrc` works from the Dock without `launchctl`;
  main's environment wins, and a failed read shows the name not set with a
  reason code. When the table read fails, the sidecar starts
  with no adapter and main still removes every name of
  `electron/knownProviderEnv.json`, a copy of the catalogue's names that a Go
  test pins to the engine's table. The bridge methods `agentSettings`,
  `chooseAgentBinary`, `connectFoundAgent`, `clearAgentBinary`, `setAgentModel`,
  `setAgentExtraNames` and `restartEngine` carry ids, names and set/not-set flags
  only. `connectFoundAgent` (ADR-0088, `electron/findAgent.cjs`) looks the program
  up on `PATH` by stat and saves it only after a native confirmation.
- **Local only.** The sidecar binds `127.0.0.1`, requires a bearer token and
  exits when the app closes its stdin.

## YAML editor (F2.1, slice E2.1)

The Editor entry opens a graph file through the native dialog, shows its YAML in
CodeMirror 6 and saves it with Ctrl/Cmd+S. The draft, undo/redo history, dirty
state and conflict handling live in `src/editor/doc.ts` and
`useGraphDocument.ts`; validation is the engine's (`POST /graphs/validate`), the
renderer holds no graph rules. Saving sends the hash of the text it opened
(`base_hash`); a file changed on disk is reported as a conflict and is never
overwritten silently. A new graph is create-only. With no graph open the
editor shows the templates as cards (`src/editor/StartScreen.tsx`, ADR-0104); "New graph" in the graph menu opens a
picker (F2.12, `src/editor/TemplatePicker.tsx`): Blank graph or one of the
templates of `.agents/templates/`, which the renderer bundles as text at build
time (`src/templates.ts`). Templates for the current system come first; those of
other systems (two of them run on Windows) are folded under "Graphs for other systems". Only the list scrolls. A template's draft is its text with only the
`id: <template id>` line replaced by the id derived from the chosen file name;
nothing else is parsed or changed in the renderer, and the engine validates the
draft like any other. An entry says only what is wrong or missing, from the F2.11
capability report (another system, `git` not ready, no AI agent connected);
notices never disable an entry. Agent templates name no agent (ADR-0089): the "AI agent" and
"Repository" choices become `set_config` edits of the draft (only names go into
`environment_refs`, never a value). The picker is a modal dialog with a
native radio group (arrow keys), Enter to create and Escape to cancel; cancelling
the dialog or the save dialog creates nothing, and with unsaved changes open the
save / discard / cancel prompt runs once a choice is made, before the save
dialog. Re-record the story answer for the agent template with
`AP_RECORD=templates node scripts/record-graph-fixtures.cjs`. The canvas, Visual/Split view
and "Save and run" come in later slices.

## Canvas (F2.1, slice E2.2)

The Editor shows the graph beside its YAML (Visual / YAML / Split). The canvas is
React Flow with one handle per declared port. Every gesture becomes an ADR-0020
operation sent to `POST /graphs/edit` with the text on screen; the answer replaces
the draft as one undo step. Whether a connection is allowed is the engine's
`can_connect` verdict, asked once when a drag starts and shown on the target
handles; nothing in `src/editor` decides it (`test/no-graph-rules.test.ts`).
Moving a node writes `metadata.layout` (ADR-0022), which never changes the
semantic version. While the YAML does not parse the canvas keeps the last good
graph read-only; files with anchors, aliases or merge keys open read-only too.
Everything is reachable from the keyboard: the node list, "Connect…" with its
engine-checked target list, Rename, Delete and the connections list.

## Issues panel (F2.4, slice E3.2)

The Issues card lists the engine's diagnostics as received: errors first, then
warnings, then by element, code and message (`src/editor/issues.ts`). Filter
All / Errors / Warnings; each issue is a button. Choosing one selects its node,
edge, port or binding on the canvas, puts the caret on its YAML line (when the
YAML is shown) and moves keyboard focus to the selection's heading; a graph-level
issue focuses the graph header. Nodes, edges and ports carry an error or warning
badge (a glyph and a word, never colour alone). While a result is out of date or
pending the list is kept and marked; if the engine cannot be reached the list is
marked out of date and running is blocked until a check succeeds. "Save and run"
names the reason it is blocked ("2 errors") and offers "Show first error".
Warnings never block a run. A text that does not parse shows one issue with its
line.

## Save and run (F2.1, slice E2.3)

"Save and run" saves a changed draft first (a refused save, such as a conflict,
stops there and starts nothing) and then shows the permissions of the saved file
in the panel New run also has (F3.9c). "Start run" there starts a run with
`graph_grant`, so the run always uses the saved bytes, never unsaved text; Cancel
or Esc starts nothing. Only the version shown can start. It is available when the
engine reports no error on the checked draft and the graph has nodes; the reason
it is not available is shown next to the toolbar. Graphs that declare inputs show
a `name=value` field. On window focus the editor looks at the file: a clean draft
follows it silently, a dirty draft gets the conflict banner (Keep mine / Reload).

Closing the window, quitting or reloading with unsaved edits asks Save /
Discard / Cancel in a native dialog (`electron/leaveGuard.cjs`); Cancel is the
default. A save that does not succeed keeps the app open and shows the editor.
The question does not wait for a busy or hung page; a crashed one closes
without it. A Windows shutdown, restart or sign-out ends the app without a
question (Electron's documentation; not tested). Holding it and asking is
specified in F2.1 requirement 18 (F2.1c), not implemented (#524).

CodeMirror (`@codemirror/state`, `view`, `language`, `lang-yaml`, `commands`,
`@lezer/highlight`, all MIT, exact-pinned) is a renderer-only, development-time
bundle dependency: it makes no network requests and is loaded lazily, so the
editor chunk (about 106 kB gzipped) is not part of the first paint. A plain
`<textarea>` cannot give accessible YAML highlighting, line numbers, or a
programmable keymap without reimplementing an editor.

F2.5a R0 provides the shell, design tokens, primitives, Storybook and UI texts
(Polish was removed later, ADR-0090). R1 redesigns Run Inspector (live graph card with Map / YAML / Split,
node detail with one attempt shown at a time; a standalone Gate node has no attempts,
so its single `gate_check`, which carries no attempt ID, is kept on the node and shown
there), Approvals (inbox and review panes)
and New run (graph, inputs, preflight steps). R2 adds the Dashboard (needs attention,
active runs, 7-day outcomes, quick actions) and, in the inspector, a run summary
(wall clock, node time, saved, retries, input and output tokens, unknown unless recorded), a per-second
timeline and a filterable event log. Those numbers are computed in the app from
the event stream (`src/insight.ts`) and carry no authority
over run state. F2.5b (ADR-0046) replaces the Dashboard with the **Inbox**, named
**Home** in the app since ADR-0105, a triage
queue (approvals waiting for you, stopped runs, running runs) beside the selected item's
evidence read from its event stream; an approval is decided in place
(`src/inbox.ts`, `src/inboxRun.ts`, `src/inboxView.tsx`, `src/InboxDetail.tsx`).
The button above the side menu collapses it to the icon rail, and the app remembers that
(`src/sidebarState.tsx`); while Settings is open the menu holds its sections.
F2.5j (ADR-0084) lets you fold Recent runs and Later in the sidebar. Later
starts closed. Use the back arrow in the inspector to return to Home,
Approvals or the editor. The Runs breadcrumb restores the list filters and
grouping when you opened the run from that list. These choices last for
one visit to the inspector. The lists read fresh data on return.
R3 adds loading and error states for every engine-backed screen (a failed read is
an error with Retry, never an empty list), a skip link and focus-to-content on
navigation, contrast-checked colours and reduced-motion support. F2.5a is
implemented; screenshots are in `docs/validation/F2.5a-screenshots/en/`.

Screens implemented from the Tarmind interface design: Runs (IA-01, list only),
Run Inspector (IA-15/16) with live map, attempts, reason/evidence and log,
Approvals (IA-17/18), New run with preflight (IA-12/13) and the YAML view of the
graph (IA-07-11, read-only), plus Settings with Appearance and the opt-in "Record run values" switch, and the profile menu with Keyboard shortcuts and About (F2.5c). Not
implemented (greyed out in the sidebar where they would live): Manage projects, Runners,
Docs; also mobile approval, onboarding, attempt compare and graph editing.

### Interface icons

Use the semantic names in `src/ui/icons.tsx` for [PixilUI Icons](https://github.com/pixilui/pixilui-icons).
Per-icon React imports bundle the artwork and motion styles locally. Keep a text label
or accessible name on the control. The SVGs are decorative. The MIT notice ships
in `../THIRD_PARTY_NOTICES`.
