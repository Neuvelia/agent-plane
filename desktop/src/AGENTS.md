# Renderer guidance

The root `AGENTS.md` applies here. This file adds navigation and contract
rules for `desktop/src/`. Read `desktop/README.md` and the active feature
spec before changing a screen, API wrapper or event view. The sibling
`desktop/electron/AGENTS.md` owns main/preload trust rules.

## Find the owner

| Concern | Start here |
| --- | --- |
| Bridge types and thin API calls | `types.ts`, `api.ts`; editor calls in `editor/api.ts` |
| Event-derived node/run/approval detail | `reducer.ts` |
| Attempt compare (F2.8a): pure model and view | `compare.ts`, `AttemptCompare.tsx`, `check.tsx` (evidence list), `ui/breakable.tsx` (identifiers wrap after `_`, `.`, `/`) |
| Node detail (F2.7), shown in the run inspector's step and attempt detail: facts, check scope, observed/reported files, activity, attempt input | `nodeDetail.ts` (pure model), `nodeDetailView.tsx`, `activity.ts` (bounded activity reducer), `eventPayloads.ts` |
| Node detail Data tab (F2.7 D): declared ports joined with bindings and recorded values; states shared with the edge inspector (`sourceValueView`) | `nodeData.ts` (pure model), `nodeDataView.tsx` |
| List polling, SSE replay/follow and reconnect | `hooks.ts` |
| Navigation, shared editor lifetime and connection badge | `App.tsx`, `connection.tsx` |
| First start loader (presentation only): the loader alone until the engine first runs, then blue columns cover it, the shell is mounted under them and comes into focus (blur, opacity) as they leave; reduced motion skips both; the shell is not mounted before; a later restart never shows it | `startup.ts` (phase, pure `nextPhase`, `useStartup`), `ui/startupLoader.tsx`, `ui/techText.tsx` (outlined-letter sweep), `startup.css`, wired in `App.tsx`; tests `desktop/test/startup.test.tsx` |
| Stopped engine (F2.5 requirement 11): the shell's state and restart, the notice on every screen, `bridgeMessage` for a rejected call, `useEngineBack` for a view that must read again | `engine.ts`, `ui/engineNotice.tsx`, `App.tsx`; the cut-off graph banner in `editor/EditorScreen.tsx` and `disconnected` in `editor/useGraphDocument.ts`; New run in `newRunSession.ts` |
| Requested permissions (F3.9c, ADR-0039): the inspector section and the panel before a run (New run, and the editor's Save and run), read-only; the engine's answer only, hidden without the route | `permissionsModel.ts`, `permissionsText.ts` (the only file naming a state), `usePermissions.ts` (asks by grant for the saved file, once per version, newest answer only; called in `editor/SidePanel.tsx`, `editor/RunPanel.tsx` and `NewRun.tsx`), `permissionsView.tsx`; `graphPermissions` in `api.ts` |
| Runs list and approvals screens | `views.tsx`, `approvalBox.tsx` (approval box and upstream context, shared with the run inspector) |
| Untrusted run text in views (F2.10): hidden characters marked; changed files of the approval context, all on request | `safeText.tsx` (over `editor/valueText.ts`), `contextFiles.tsx` |
| A secret search that was not done or was done in part (ADR-0029, "secrets on Windows", S5): its words in place of the green verdict, never a success mark | `secretSearch.ts`, used by `status.tsx` (`VerdictPill`), `inspector/parts.tsx`, `InboxDetail.tsx`, `reducer.ts` (event log row); test `desktop/test/secret-search.test.tsx` |
| Why a failed node failed (red check, else diagnostic code, else failure kind) and the codes shown as a sentence | `failureReason.ts`, used by `inspector/model.ts`, `inspector/Detail.tsx`, `inboxRun.ts`, `overview.tsx` |
| Run inspector, revised (F2.5g, ADR-0072): verdict, "What happened" timeline, attempt detail, overview entry, styles | `inspector/model.ts` (pure), `inspector/RunInspector.tsx`, `inspector/Body.tsx` (timeline beside the selected detail), `inspector/Timeline.tsx`, `inspector/Detail.tsx`, `inspector/parts.tsx` (`CheckCard` keeps the F2.7 check facts), `inspector/Overview.tsx` (F2.5/F2.6 cards, `GraphMap.tsx`), `inspector/inspector.css` |
| New run with preflight (F2.5e): view, state, pure preflight model; the per-run max concurrency (ADR-0064): stepper bounds, request value, the typed 422 and the value a run recorded (`concurrency.ts`, shown in `RunIdentity` in `overview.tsx`) | `NewRun.tsx`, `concurrency.ts`, `newRunCheckRow.tsx` (the preflight row), `NewRunRepositories.tsx` (F2.13: Agent workspace against the repository list, pending change, Save to graph file), `useNewRun.ts`, `newRunSession.ts` (pick/grant ordering, pending change, the F2.14 requirement 9 block), `newRunPorts.ts` (the session's ports, state and the pending-change write), `settledPick.ts` (arrow-key picks), `newRunModel.ts`, `preflight.ts`; the confirmation summary of an Agent graph and the typed Agent start refusals (F2.14 requirements 7, 8, 9a, 11, 12): `NewRunSummary.tsx`, `runSummaryModel.ts` (pure), `agentRefusal.ts` (by `error.code`), `agentVerification.ts` (badge from `agentVerification.json`, never a list in code) |
| Export of a run (F3.7c, ADR-0100): "Export…" (JSON, CSV) in the run inspector bar, unavailable with a reason while the run runs, loads or could not be stored; main reads, asks for the file and writes it | `RunExport.tsx` (the editor's `Menu`), `exportRun` on the bridge; test `desktop/test/run-export-control.test.tsx` |
| Cancel of a running run (ADR-0079): typed outcome of `POST /runs/{id}/cancel` by `error.code`, the control derived from the run's `cancel_requested`/`run_finished` and the view phase, one request per click, shown in the run inspector bar and the Inbox's running item | `cancelModel.ts` (pure), `useRunCancel.ts`, `RunCancel.tsx`; `cancelRun` in `api.ts` |
| Resume of an interrupted run (F3.3a, ADR-0097): the engine's `resume` member of `GET /runs/{id}` decides whether the button is offered; typed refusals of `POST /runs/{id}/resume` by `error.code`; uncertain steps go into `retry` only from the dialog; approvals stay with the approval panel; shown in the run inspector and the Inbox | `resumeModel.ts` (pure), `useRunResume.ts`, `RunResume.tsx`; `resumeRun` in `api.ts` |
| Tier, adapter and escalation reason of an attempt (F1.6b): read from `attempt_started` (schema 22), shown as text under the attempt heading, absent without tiers | `attemptTier.ts` (pure), `inspector/TierLine.tsx` |
| Check before attempt 1 of a loop (F1.4c): read from `baseline_check` (schema 23; its golden proof from schema 28), shown as text in the step's Summary, absent without the event | `baselineCheck.ts` (pure), `inspector/BaselineSection.tsx` |
| Inbox triage queue (F2.5b): queue, detail, decision in place | `inbox.ts`, `inboxRun.ts`, `inboxView.tsx`, `InboxDetail.tsx`, `ui/glyphs.tsx` |
| Recorded blast radius of an approval request (F3.9d T4, ADR-0078): read from `approval_requested` or `GET /approvals`, shown as text in the approval panel and the Inbox, never computed | `blastRadius.ts` (pure), `blastRadiusView.tsx` |
| Icon rail and side menu (F2.5j, ADR-0105): brand mark, Home (route `inbox`), titled menu with New run, Projects, Recent, Later; the collapsed preference and its button; Settings portals its section list into the menu (`navHost`) | `ui/shell.tsx`, `sidebarState.tsx`, `ui/Projects.tsx`, `sidebarRecent.tsx`, `ui/icons.tsx`; test `desktop/test/side-menu.test.tsx` |
| Event-derived run insight | `insight.ts` |
| Edits made faster than the engine answers: which wait and which are refused (F2.2 requirement 8, #535) | `editor/opQueue.ts`, `applyOps` in `editor/useGraphDocument.ts`; test `desktop/test/edit-queue.test.tsx` |
| Graph draft, canvas and YAML presentation | `editor/doc.ts`, `editor/useGraphDocument.ts`, `editor/GraphCanvas.tsx` |
| Holding a close, quit or reload while something is unsaved (F2.1): `useGraphDocument.ts`; a control with a change not yet in the document carries `data-unsaved`, a new-entry field `data-entry`; a `TextCommit` owner answers `KEPT` to keep refused text | `editor/useGraphDocument.ts`, `editor/inspector/TextCommit.tsx`; tests `desktop/test/unsaved-on-leave.test.tsx`, `unsaved-fields.test.tsx` |
| Shared controls (`SegmentedControl` owns the sliding thumb and `disabled`, #220), design and texts | `ui/`, `design/`, `i18n/` |
| Settings (F2.5f): section list, groups, Agents and About panes; appearance (System/Light/Dark) and the opt-in "Record run values", "Record file diffs" and "Keep full Shell logs" switches | `settings/` (recording preference held by Electron main; Settings, Agents rows (F2.14): main's agent settings joined with the report in `settings/agentConfig.ts` (pure), `settings/useAgentSettings.ts`, `settings/agentRowConfig.tsx`, by adapter id only, never a path or value; Connect for a found agent (`canConnect`, ADR-0088) and the missing-key sentence (`missingKeys`), with extra names and variables under a closed Advanced; capability report via `settings/useEngineReport.ts`, also used by Welcome; the engine's max concurrency, `engineMaxConcurrency` in `capabilities.ts`, also bounds the New run stepper) |
| Settings, Agents, Billing pages (F3.10b, ADR-0108): one button per provider; it passes an ID through `openBillingPage`, and main holds the addresses | `settings/billing.tsx`; tests `desktop/test/settings-billing.test.tsx`, `desktop/test/billing.test.ts` |
| Settings, Execution, Default max concurrency (F2.5i): main's view (`ap:executionSettings`), the step that saves at once through `ap:setMaxConcurrency`, its notices and Restart engine; a restart it causes reads `GET /capabilities` again | `settings/executionModel.ts` (pure), `settings/useExecutionSettings.ts`, `settings/execution.tsx`; tests `desktop/test/settings-execution.test.tsx` |
| Profile menu, Keyboard shortcuts and About (F2.5c) | `ui/profileMenu.tsx`, `ui/menuKeys.ts`, `ui/presence.ts`, `ui/dialogs.tsx` |
| Theme choice (System/Light/Dark) and `data-theme` (F2.5c, ADR-0047) | `theme.tsx`; light tokens in `design/tokens.json` |
| Local profile name (F2.5h): the `tarmind.profileName` preference, its one normalisation rule, initials, the provider and the field hook; the avatar and display name of the sidebar row and menu header; the optional field in setup step 1 and the Settings row | `profileName.tsx`, `ui/profileAvatar.tsx`, `setupSteps.tsx` (`NameRow`), `settings/groups.tsx` (`ProfileNameRow`) |
| Full Shell log of a step (F3.5, ADR-0074): artifact list from `GET /runs/{id}`, states, first-MiB text through `readArtifact` | `artifacts.ts` (pure), `useRunArtifacts.ts`, `inspector/FullLog.tsx` (in the Log tab of `inspector/Detail.tsx`; its `CheckOutput` shows the `test_output` artifacts of F3.5a) |
| Recorded run values and "Show values from run" (F2.3 E5b.1) | `values.ts`, `valuePicker.ts`, `useRunValues.ts`, `ValuePickerView.tsx` |
| Edge inspector: states, safe value text, Copy, session recording hint (F2.3 E5b.2) | `editor/edgeValue.ts`, `editor/EdgeInspector.tsx`, `editor/EdgeValueBox.tsx`, `editor/valueText.ts`, `useSessionRecording.ts` |
| JSON field select on bindings (F2.3b): the field for json sources, `set_edge_select`, the selected value on the target | `editor/selectable.ts`, `editor/SelectEditor.tsx`, `editor/AddBindingForm.tsx`, `selectedInputSlot` in `values.ts`; tests `desktop/test/select.test.tsx` |
| First start (F2.11, ADR-0087): full-window three-step setup, shown once; pure card and draft rules; agent row states, install commands and sign-in table; agents step; other steps, icons, Create outcome, styles | `welcome.tsx`, `setup.ts`, `setupAgents.ts`, `setupAgentsStep.tsx`, `setupSteps.tsx`, `setupIcons.tsx`, `setupCreate.ts`, `setup.css`; capability report, the shared `CapabilityView` type, the one row-tone mapping `rowTone` and first-run flag in `capabilities.ts`; Connect and the missing-key rule from `settings/agentConfig.ts` |
| New graph picker, start screen, bundled templates, draft and notices (F2.12); agent and repository edits of a new draft | `editor/TemplatePicker.tsx`, `editor/StartScreen.tsx`, `editor/TemplateSetup.tsx`, `templatePreview.ts`, `editor/AgentChoice.tsx`, `templates.ts`, `templateAgent.ts`, `templateFill.ts` |
| Command palette and global shortcuts, one listener for every app chord (F2.5d) | `palette.ts` (pure model), `ui/CommandPalette.tsx`, `useShortcuts.ts`, wiring in `App.tsx` |
| Story fixtures and bridge substitute | `screens.stories.tsx`, `storybook/bridge.tsx`, `storybook/fixtures.ts` |

## Preserve these contracts

- The renderer reaches the Go sidecar through `window.tarmind`, never a
  direct network, Node or filesystem API. Electron main owns the token and
  allowed routes. Keep `api.ts` and `editor/api.ts` as thin bridge wrappers;
  coordinate any bridge or API shape change with their owning packages.
- A bridge call can reject (no engine). Show `bridgeMessage(e)`, never the raw
  message, and clear busy flags in `finally`. Main registers
  open graphs again after a restart (#505): say a graph is cut off only when main
  names its handle (`onGraphsLost`), and keep its text.
- A commit with no verdict from the engine answers `KEPT`, never `false`: the
  typed text stays in its field (`data-unsaved`) with the reason. Leaving the
  graph and the cut-off banner count such fields.
- `reducer.ts` is the source of detailed run and node state. Apply events in
  sequence order, ignore replayed sequence numbers, preserve the input state
  and reconstruct the same view from stored and live events. The API graph
  summary supplies node IDs and dependencies; `GraphMap.tsx` derives their
  display positions. Events supply status, attempts, checks and approval
  facts. Do not infer execution transitions from timers or HTTP decision
  responses. The approvals inbox and run list are API lists.
- `useRunStream` may batch rendering but must apply every event in order.
  Only the server's explicit `end` completes a stream. If it is lost while
  the run is still active, keep the last reduced state and offer reconnect;
  a loss after `run_finished` does not reopen a completed run. A nonempty,
  normally ended log without a terminal run event is interrupted, and so is
  every node that started and never finished, unless the store reports the run
  as `running` (a writer in another process holds it); then `liveElsewhere.ts`
  re-reads only the run's status every few seconds and re-subscribes when it
  changes, and nothing is settled before the store has answered. `usePoll`
  is for lists, and a failed list read is an error with Retry, never an empty
  list or stale data shown as current. Preflight displays the engine's
  diagnostics rather than validating graph semantics in TypeScript.
- Inbox and inspector insight are pure views of reduced events or API
  lists. Preserve bounded log/event rows and timeline columns. Do not
  fabricate missing durations or token usage; show unknown where a KPI
  cannot be computed. UI state can hold selection, navigation and draft text;
  it must not become a second scheduler or authority for run status.
- The editor holds a local YAML draft, history and conflict state in
  `editor/doc.ts`/`editor/useGraphDocument.ts`; that is distinct from run
  state. The sidecar validates text, applies canvas operations and decides
  `can_connect`; `editor/layout.ts` supplies visual positions, not graph
  validity. A canvas edit uses the engine's returned text. Treat graph text,
  diagnostics and logs as untrusted display data.
- The app is English only (ADR-0090). Put UI text in `i18n/en.ts`; keep event types, IDs,
  paths, commands, YAML, diagnostic codes and engine messages as received.
  Use generated `design/tokens.css` and the documented overrides. Keep
  keyboard access, visible focus, non-colour status cues and reduced-motion
  behavior. Stories use recorded events/API fixtures through the in-memory
  bridge, not hand-built run state or a live sidecar.

Read `docs/features/F2.5-live-map.md`,
`docs/features/F2.5a-desktop-redesign.md`,
`docs/features/F2.1-graph-canvas.md`,
`docs/adr/0019-local-run-store-and-loopback-api.md`,
`docs/adr/0020-graph-edit-operations.md`, and
`docs/adr/0021-local-graph-document-api-and-write-trust.md` for the relevant
contracts. F2.1 is delivered in slices; do not treat future editor behavior
as implemented merely because the full spec describes it.

## Choose regression tests

- Requested permissions (F3.9c): `desktop/test/permissions.test.tsx` over fixtures recorded by
  `scripts/record-graph-fixtures.cjs` (`AP_RECORD=permissions`); stories `Screens/Inspector/Permissions*`, `Screens/New run/Permissions*`.
- Run inspector, revised (F2.5g: step order, verdict, default selection, retry note, `attempt_diff` per attempt, the screen in a DOM): `desktop/test/run-inspector-model.test.ts`, `desktop/test/run-inspector.test.tsx`; fixture `test/fixtures/fix-issue-failed.json` is recorded by `cmd/tarmind/run_inspector_fixture_test.go`; stories `Screens/InspectorRevised*`.
- A resumed run in the inspector (F3.3 `run_resumed`: abandoned node runs, pairing of attempts inside one node run): `desktop/test/resumed-run.test.tsx`; fixture `test/fixtures/resumed-loop.json`.
- Resume control, its dialog and the "Make runs resumable" preference and flag (F3.3a): `desktop/test/resume.test.tsx`; the story bridge answers resume through `BridgeRun.resume`.
- Attempt tiers in the run inspector (F1.6b): `desktop/test/attempt-tier.test.tsx`; stories `Screens/InspectorAttemptTiers*`.
- Check before attempt 1 (F1.4c): `desktop/test/baseline-check.test.tsx`; stories `Screens/InspectorBaseline*`.
- Event reduction, replay and stream loss: `desktop/test/reducer.test.ts`;
  schema-10 `value_recorded` streams leave run views unchanged:
  `desktop/test/schema10.test.ts`.
- Settings recording preference and serve flags: `desktop/test/recording.test.tsx`; the pane's visible warnings and "not active" line: `desktop/test/recording-pane.test.tsx`;
  Settings sections, Soon rows, save notices, Agents order, pill tone and diagnostics (F2.5f); the shared `SegmentedControl` (disabled, thumb after measurement): `desktop/test/segmented-control.test.tsx`;
  `desktop/test/settings.test.tsx`, stories `settings/settings.stories.tsx`;
  Settings, Agents rows (F2.14: table order, Detect join, Connect visibility, missing keys, choose/clear by id, model, extra names, `{name, set}`, restart notice, table-read failure): `desktop/test/settings-agents.test.tsx`, stories `Screens/Settings/Agents*`.
- Run overview selectors and views (F2.6: waits, critical path, outcome, node filters, timeline segments): `desktop/test/overview.test.ts`, `desktop/test/overview.test.tsx`.
- Recorded values (F2.3 E5b.1: `values.ts` reducer, `valuePicker.ts` picker rules, `useRunValues.ts`, `ValuePickerView.tsx`; values stay out of `reducer.ts` and never touch storage or console): `desktop/test/edge-values.test.ts`, `desktop/test/edge-values-view.test.tsx`.
- Edge inspector (F2.3 E5b.2: the ten states and their precedence, `\uXXXX` marks for control and bidirectional characters, JSON formatting that never changes a literal, Copy only on click, text only, no link or storage): `desktop/test/edge-inspector.test.tsx`, stories `editor/edgeValue.stories.tsx`.
- Welcome screen, capability text, the shared row tone and first-run flag: `desktop/test/capabilities.test.tsx`; the four-step setup (verdict, cards, draft, motion budget, CSS layering) in `desktop/test/setup.test.tsx`, and its DOM behaviour under jsdom (no sidebar or shortcuts, row actions, Connect, Create button, template radio names, one capability read) in `desktop/test/setup-dom.test.tsx`.
- Template picker, draft (only the `id` line changes), notices and template texts: `desktop/test/templates.test.tsx`; the agent choice: `desktop/test/template-agent.test.tsx`; no YAML parsing or graph rule in the picker: `desktop/test/no-graph-rules.test.ts`.
- Attempt compare model and view: `desktop/test/compare.test.tsx`; identifier break points: `desktop/test/breakable.test.tsx`.
- Node detail (F2.7: facts, check scope, files and diff summary, activity and its bounds, attempt input, log cut marker, replay equality): `desktop/test/node-detail.test.tsx` (jsdom), `desktop/test/node-detail-model.test.ts`; fixture `test/fixtures/agent-progress.json` is recorded by `internal/runtime/desktop_progress_fixture_test.go`. Data tab states: `desktop/test/node-data.test.tsx` (jsdom); values stay out of `reducer.ts`.
- Command palette (F2.5d: filtering, `>`/`#` scopes, Tab, active row, shortcuts, dialog/combobox markup, states): `desktop/test/palette.test.ts`, `desktop/test/palette-view.test.tsx`, DOM behaviour under jsdom in `desktop/test/palette-dom.test.tsx` (the file opts in with `// @vitest-environment jsdom`; jsdom has no `<dialog>` methods, so the test stubs them), stories `ui/palette.stories.tsx`.
- API/list/preflight failures: `desktop/test/api.test.ts`,
  `desktop/test/preflight.test.ts`; New run inputs, preflight rows and headline over
  recorded engine answers: `desktop/test/new-run.test.tsx`; pick and grant ordering:
  `desktop/test/new-run-session.test.ts`; the max concurrency stepper, request, typed 422 and
  "not recorded" below schema 19: `desktop/test/new-run-concurrency.test.tsx`; the Agent confirmation summary, badge and
  start refusals (F2.14): `desktop/test/new-run-summary.test.tsx`; stories `NewRun.stories.tsx` (`AgentSummary*`, `AgentRefused*`).
- Inbox queue and detail selectors (F2.5b): `desktop/test/inbox.test.ts`; stories `Screens/Inbox*`.
- Blast radius in the approval panel and the Inbox (F3.9d T4): `desktop/test/blast-radius.test.tsx`; stories `Screens/Blast radius` (`blastRadius.stories.tsx`).
- Timeline and bounded event detail:
  `desktop/test/insight.test.ts`.
- Editor draft/layout and absence of local graph rules: `desktop/test/editor-doc.test.ts`,
  `desktop/test/editor-layout.test.ts`, `desktop/test/no-graph-rules.test.ts`.
- For rejected canvas connections, inspect `editor/GraphCanvas.tsx` and
  `editor/editor.stories.tsx`; add a focused behavior test when changing that
  path. The static no-graph-rules test does not test refusal UI behavior.
- Profile menu, theme preference, shortcuts and About (F2.5c):
  `desktop/test/profile-menu.test.tsx`, `desktop/test/shell-dialogs.test.tsx`;
  the menu's keyboard model runs in a real browser in `npm run stories:test`.
- Local profile name (F2.5h: normalisation, storage that throws, initials, neutral fallback, long-name ellipsis, no hard-coded identity, story coverage): `desktop/test/profile-name.test.tsx`; typing on the welcome screen and in Settings, Skip, live update of the sidebar row and menu header, reload: `desktop/test/profile-name-dom.test.tsx`. The name is renderer-only: it never goes through `api.ts` or `window.tarmind`; stories pin it with the `profileName` parameter.
- Texts, design, accessibility and stories: `desktop/test/i18n.test.ts`,
  `desktop/test/english-only.test.tsx` (ADR-0090),
  `desktop/test/tokens.test.ts`, `desktop/test/contrast.test.ts`,
  `desktop/test/a11y-static.test.ts`, `desktop/test/stories.test.ts`.

Run focused Vitest files first, then `npm run check` in `desktop/` and
repository `make check`. For changed desktop behavior, follow the real
Electron/story checks in `desktop/README.md` when relevant. Update this guide
when an owner or contract changes.
