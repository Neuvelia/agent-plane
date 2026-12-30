# Local API package guidance

The root `AGENTS.md` applies here. This guide covers `internal/api/` source
and tests. Read the active feature spec and ADR before changing an HTTP,
document or event contract.

## Find the owner

| Concern | Start here |
| --- | --- |
| Listener, authentication, routes, run start, validation and SSE | `server.go` |
| Live event replay and pending human decisions | `hub.go` |
| Graph grants, open/edit/stat/save and file checks | `docs.go` |
| Graph document response types | `docs_dto.go` |
| Requested permissions of a graph, `POST /graphs/permissions` (F3.9c, ADR-0039): `{grant, policy_mode?}` for the saved file only (no `text`, ADR-0073 decision 3), read-only, no write trust; an invalid graph answers diagnostics and no report | `permissions.go`; the report, sources and blockers behind `Server.Permissions` in `cmd/tarmind/permissions.go` |
| Uncommitted-file count of shared Agent workspaces in a granted validate (ADR-0073) | `workspace_state.go`; counting in `internal/gitstate/count.go`, wiring in `cmd/tarmind/workspacecount.go` |
| Inspector data: node-type descriptors, Advanced entries, independence (F2.2) | `inspector.go`, `inspector_dto.go` |
| Read-only capability report routes (ADR-0025) | `capabilities.go`; detection in `internal/capability` |
| Server stop: routes that start processes are wrapped in `owning` (cancelled at once, killed 3 s after the stop began, given up at 5 s); a probe calls `refuseStopped` before reading a failure. A run start or resume owns its checks (`OwnChecks`) and its preflight (`runtime.Options.OwnPreflight` = `OwnWork`), never the run itself | `owned.go` |
| Run cancel route `POST /runs/{id}/cancel` (ADR-0079) | `cancel.go`; the record-then-cancel operation in `internal/runtime/cancel_handle.go` |
| Artifact content route and `artifacts[]` on `GET /runs/{id}` (F3.5 T4, ADR-0074) | `artifacts.go`; the reader and listing in `internal/store/artifact_read.go`, `artifact_list.go` |
| Run export route `GET /runs/{id}/export?format=json\|csv` (F3.7c, ADR-0100): read-only, the bytes of `runs export`; 409 `run_running` | `export.go`; the shared read and render in `cmd/tarmind/runsexport.go` |
| Resume route `POST /runs/{id}/resume` (F3.3 T9) and background execution of a started or resumed run | `resume.go`, `dispatch.go`; composition and every precondition in `cmd/tarmind/serveresume.go` |
| CLI composition of store, validators and executors | `cmd/tarmind/serve.go` |
| Node-type catalogue from the validators' descriptors | `cmd/tarmind/catalogue.go` |
| Renderer forwarding and sidecar token ownership | `desktop/electron/main.cjs`, `desktop/electron/allowlist.cjs` |
| Native graph choice and recent-file grant registration | `desktop/electron/graphs.cjs` |

## Preserve these contracts

- The API observes and steers runs; `runtime` owns scheduling, retries and
  state transitions. `StartFunc` and `ValidateDefinition` are composition
  seams. Keep execution decisions and concrete executor wiring out of this
  package. `POST /runs` accepts exactly one of `graph_path` and `graph_grant`, and with
  a grant an optional `graph_version` that the start must match (ADR-0021);
  a grant resolves to the saved file, not unsaved editor text. Its optional
  `max_concurrency` (ADR-0064, `concurrency.go`) may only lower
  `Server.MaxConcurrency` (the `serve --max-concurrency` value): 400 for a
  non-integer or a value below 1, 422 `max_concurrency_above_limit` above it,
  checked after the graph fields and before the grant lookup. The `StartFunc`
  gets it in `StartRequest`; zero means the default.
- Keep the listener on `127.0.0.1` with an ephemeral port, every route behind
  the bearer-token and exact `Host` checks, and responses without CORS headers.
  Keep request bodies bounded, reject unknown JSON fields and data after the
  one JSON value (`decodeSingleJSON` in `body.go`). Do not log the
  token, graph text or unredacted input.
- In the production `serve` composition, the store append precedes the hub
  sink, so clients see only events accepted by the store. Preserve that
  ordering when changing the composition; `Hub` alone does not enforce
  persistence. Live SSE replays from sequence zero and follows without gaps
  or duplicates. It emits `end` on completion or `error` on persistence
  failure. Runs in this process's hub, including finished ones, replay from
  memory; other finished runs replay from the store. Preserve the distinction
  between a persistence failure and an ordinary run failure. Shutdown cancels
  active runs and admits no new runs.
- Opt-in recorded values (`value_recorded`, ADR-0023) are ordinary events:
  clients read them through `GET /runs/{id}/events`, live or from the store.
  Do not add a second values route or side store. Recording and redaction
  are fixed per server by `serve --record-values` and `--redact-env`; the
  `serve` starter refuses a graph that holds a configured secret before a run
  exists. Run summaries carry `graph_version` from the store.
- `POST /runs` start latch (`startGate`, `BeginRun`; ADR-0060 decision 4): a
  client that disconnects before its run began cancels the start context, and
  the `StartFunc` then creates no run, for every graph (Shell-only included),
  not only for one refused by the Agent checks. A `StartFunc` calls
  `BeginRun` right before it creates the store writer; once it has, the run
  outlives the request and only shutdown stops it. A
  refused start's body is the error envelope with an optional reason `code`
  (`workspace_not_registered`) and a top-level `nodes` list of node ids, never
  paths; `nodes` is omitted from every other refusal.
- `POST /runs/{id}/resume` (F3.3 FR8) only steers: the `ResumeFunc` checks,
  plans and executes. It calls `BeginRun`, then `ResumedRun.Open` with the
  recorded log before it appends, so the hub serves the whole log of the run at
  any moment; a resume that appends nothing is taken back from the hub with
  `ResumedRun.Withdraw`, only its own entry, and a withdrawn entry is never
  restored. A run
  this server is executing answers `409 E_RESUME_LOCKED`. A refusal keeps the
  lists of `runs resume --json` as top-level `nodes`, `pids`, `values` and
  `paths`. `Hub.Decide` forgets an earlier decision of the node run it waits for.
- A run whose work returned gets no further event: its streams end also without `run_finished`, as after a hangup of a
  resumable run (ADR-0091), and its status is then read from the store.
- A `StoppedError` (appended, then no node started) marks the live run stopped:
  not live, its stream ends with `error` code `resume_stopped`.
- `GET /runs/{id}` returns `graph_summary` (`graph_summary.go`), derived on read
  from the run's stored graph snapshot: nodes with declared `inputs`/`outputs`
  (name, type, required; sorted by name), node-level `edges`, and port-level
  `bindings` `{source: {node, port} | {input}, target: {node, input}}` sorted
  by target then source (F2.7, ADR-0019 amendment). Names and types only, never
  configuration or values; an unparsable snapshot gives empty collections.
- `GET /runs/{id}/artifacts/{artifact_id}` (F3.5, ADR-0074 decision 8) takes
  only an id matching `^sha256-[0-9a-f]{64}$` that an `artifact_recorded` event
  of that run names; it never takes a path. It serves through
  `store.OpenArtifact` (Lstat of both levels, `SameFile`, whole-file hash
  before any header) from the same handle, as `text/plain; charset=utf-8` for a
  log or `application/octet-stream`, with `Content-Disposition: attachment`,
  `nosniff` and `no-store`; never a type taken from the event. Unknown,
  malformed or symlinked: 404 `not_found`; missing file: 404 with
  `state: missing`; mismatch: 409 `corrupt` with `state: corrupt` and no bytes.
  One `Range` is served; a multi-range request gets the whole body. No answer
  carries a path. `GET /runs/{id}` lists `artifacts[]` (metadata, producer,
  `state`), never a path; `runs show` adds the file `location`.
- `POST /graphs/edit` refuses operations that change secret bindings with
  `secrets_read_only` (HTTP 422, text unchanged; the rule lives in
  `internal/adapter/yamlgraph/edit/secrets.go`). `PUT /graphs/save` still writes
  any text (ADR-0021), so declarations stay editable as text; do not add a
  route that creates or edits secrets or returns their values.
- A new route that starts a process is registered through `s.owning(...)`, so a
  stopping server leaves no process of it (F3.4, #555). A detection that
  outlives its request is awaited too.
- No route takes a command. Every new route must be added to `routeInventory`
  in `route_inventory_test.go` and its body must not carry a command, argv,
  script or environment; list a new body type in `requestBodyTypes` there.
  Commands enter only through graph files on disk (ADR-0019, ADR-0021).
  Graph text (`PUT /graphs/save`) and edit operations (`POST /graphs/edit`) are
  the ADR-0020/0021 document contract, not command fields; an open-typed body
  field needs an entry in `openFields` with a reason. Query, form, header and
  path-value keys read with a string literal must not be command-like either
  (`TestNoRouteReadsACommandOutsideTheBody`); only `internal/api` is scanned,
  as it is the only package that registers routes.
- Human decisions are scoped to both run ID and node-run ID. The first
  accepted decision wins; a repeat for that run returns 409 with the original
  decision, while a different run gets 404. Cancellation must not discard a
  decision already accepted by the provider. The runtime emits the approval
  facts; the API must not invent state from the HTTP response.
- `GET /approvals` returns each pending `PendingApproval` with the optional
  `blast_radius` the engine computed (F3.9d, ADR-0078), copied from
  `run.ApprovalRequest`. The API never computes or changes it and omits it
  when the engine did not compute one (`approvals_blastradius_test.go`).
- A graph-document grant is an opaque, bounded, process-local capability for
  a path Electron main registers after a native file choice or from its
  recent-graphs list. The sidecar checks paths, regular files and symlinks;
  Electron main keeps the API token and uses an exact renderer route
  allowlist that excludes grant registration and revocation. The API's bearer
  token alone does not distinguish Electron main from a renderer that somehow
  obtained it. Existing read/run endpoints still accept `path`/`graph_path`
  for clients other than the desktop renderer, whose main process refuses
  those keys (ADR-0021, decision 9); write endpoints must stay grant-only.
- `POST /graphs/edit` applies `graph/edit` operations in memory. Only
  `PUT /graphs/save` writes the granted file. Preserve text/size limits,
  `base_hash` conflict responses, symlink and directory rechecks, atomic
  replacement, file mode and create-if-absent behavior. Do not treat the
  in-memory edit hash as the file's save precondition. Document validation
  composes graph rules with executor configuration checks when supplied;
  `graph.Validate` alone does not cover those configurations.
- `workspace_state` (ADR-0073) is attached to `node_info` only for a validation by `grant`, only for Agent
  nodes that share their working tree, and never from a path or text the request supplies. It is counts
  only, with a closed set of `reason` codes when unknown (never 0, never a path, never Git text), and an
  unreadable workspace is `unknown`, not an HTTP error. `Server.WorkspaceCount` is the seam; this package
  never starts Git. Keep the step bounded and de-duplicated per workspace.
- `Server.NodeTypes` is a composition seam like `ValidateDefinition`: this
  package never imports executors or decides which Gate kinds a type offers.
  The inspector DTOs copy descriptors field by field; keep them separate from
  `internal/fields`. Advanced entries are read from the YAML tree and never
  rewrite the document (F2.2 requirement 4).

Read `docs/features/F2.5-live-map.md`, `docs/features/F2.9-run-store.md`,
`docs/features/F2.10-human-node.md`, `docs/features/F2.1-graph-canvas.md`,
`docs/adr/0017-human-node-and-local-approval.md`,
`docs/adr/0019-local-run-store-and-loopback-api.md`, and
`docs/adr/0021-local-graph-document-api-and-write-trust.md` for these
contracts. The desktop bridge is an additional trust boundary, not an API
authentication mechanism.

## Choose regression tests

- Auth, routes, lifecycle, store/SSE and decisions: `server_test.go`.
- Export route refusals and headers: `export_test.go`; bytes against the command: `cmd/tarmind/export_route_test.go`.
- Resume route around its `ResumeFunc`: `resume_test.go`; the route against the
  command: `cmd/tarmind/resume_api*_test.go`.
- Artifact route headers, Range, 404/409, symlinks and `artifacts[]` states:
  `artifacts_test.go`; a fresh built `serve` and `runs show`:
  `cmd/tarmind/runs_artifacts_test.go`.
- `POST /runs` `max_concurrency` contract and check order: `concurrency_test.go`;
  served and CLI runs recording it: `cmd/tarmind/serve_concurrency_test.go`.
- Run state the store derives (`interrupted_at_sequence`, `running` for a run
  live in another process, `unsupported` runs and their typed 422
  `unsupported_schema`): `runstate_test.go`. The hub overlay only ever upgrades
  a store status to `running`; keep it that way.
- Grants, edit/save conflicts, path safety, limits and DTOs: `docs_test.go`.
- Permissions route: `permissions_test.go`; CLI equality, server mode and preflight blockers:
  `cmd/tarmind/permissions_route_test.go`.
- Workspace counts in a granted validate: `workspace_state_test.go`; real repositories:
  `internal/gitstate/count_test.go`.
- Inspector descriptors, Advanced entries and independence: `docs_inspector_test.go`;
  the real catalogue: `cmd/tarmind/catalogue_test.go`.
- CLI composition: `cmd/tarmind/serve_test.go`; CLI/API diagnostic parity:
  `cmd/tarmind/validation_test.go`.
- Body rules common to every route (one JSON value, caps): `body_test.go`.
- Capability routes, single flight and body rules: `capabilities_test.go`;
  detection itself: `internal/capability/capability_test.go`.
  `engine.max_concurrency` (`{default, limit}`, both the `serve --max-concurrency`
  value, absent rather than zero without one) is additive within report
  version 1 (ADR-0064).
- Renderer route exposure: `desktop/test/allowlist.test.ts`.
- Repository grant routes (`POST /repositories/grants`, `DELETE /repositories/grants/{grant}`, ADR-0063) are main-only, hold an in-memory set of at most 50 canonical roots and never put a path in a refusal, log or event; a `not_repository_root` refusal carries only `root_label`, the root's base name (F2.13 requirement 3): `repositories_test.go`.

SSE uses Electron main's separate `ap:subscribe` bridge in
`desktop/electron/main.cjs`, not the generic request allowlist.

Run `go test ./internal/api/...` before `make check`. For changes to hub
concurrency, streaming or cancellation, also run
`go test -race ./internal/api/...`. Run the relevant CLI or desktop tests
when changing a cross-component boundary. Update this guide when a named
owner or contract changes.
