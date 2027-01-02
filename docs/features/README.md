# Feature specifications

Feature status is tracked in `docs/roadmap/features.yaml` (generated view: `docs/roadmap/STATUS.md`,
ADR-0038). The status column below is informative; the registry wins on any disagreement.
New specs start from `_template.md` and its "Roadmap criteria" section (`prompts/new-spec.md`).

A feature spec is the executable contract for one roadmap item.

Implementation should not begin for a non-trivial roadmap feature until its spec has measurable acceptance criteria.

## Phase 0 - implemented

- `F0.1-graph-definition-schema-v0.md`
- `F0.2-graph-validator-and-lint.md`
- `F0.3-data-bindings.md`
- `F0.4-dag-scheduler.md`
- `F0.5-shell-node.md`
- `F0.6-event-model.md`
- `F0.7-cli-runner.md`

Derived, implemented: `F0.1a-agentctl-graph-import.md` (ADR-0069 accepted 2026-12-21; one-way import of agentctl YAML v1 graphs, #206).

## Phase 1 - Agent Loop

F1.1 is implemented with a test-only mock and generic runtime dispatch; its
contract decisions are in ADR-0009. F1.2 adds explicit Codex CLI routing and
Git-derived evidence (ADR-0010), verified by a real disposable-repository smoke.
F1.3 adds bounded normalized progress (ADR-0011). F1.4 adds deterministic Gate checks (ADR-0012). F1.5 adds versioned Check Results (ADR-0013), F1.6 bounded correction
attempts (ADR-0014), and F1.7 static-unit envelopes/immutable runtime acceptance
(ADR-0015). Shared files remain mutable; the real-Codex F1.7 demo was executed on
2026-11-17 (`docs/validation/F1.7-real-codex-demo.md`). F1.8 adds opt-in
Git-observed changed-files scope checking (ADR-0016). See `docs/roadmap.md` for the complete ID catalog,
dependencies and phase exit criteria. A roadmap entry is not an executable
feature contract.

| Feature | Spec status |
| --- | --- |
| `F1.1-agent-adapter-contract.md` | Implemented; contract mock only |
| `F1.2-first-coding-agent-adapter.md` | Implemented; real Codex smoke verified |
| `F1.3-unified-streaming.md` | Implemented; ADR-0011 |
| `F1.4-gate-node.md` | Implemented; ADR-0012 |
| `F1.5-check-result-contract.md` | Implemented; ADR-0013 |
| `F1.6-correction-loop.md` | Implemented; ADR-0014 |
| `F1.7-return-envelope-scoped-retry.md` | Implemented; ADR-0015 |
| `F1.8-changed-files-scope-check.md` | Implemented; ADR-0016 |
| `F1.2b-claude-code-adapter.md` | In progress; ADR-0051; tested with a fake CLI and one manual macOS run with an API key (`docs/validation/F2.14-desktop-agents.md`); spike and smoke NOT RUN |
| `F1.2c-gemini-cli-adapter.md` | In progress; ADR-0054; fake CLI only, spike and smoke NOT RUN |
| `F1.2d-cursor-cli-adapter.md` | In progress; ADR-0053; fake CLI only, spike and smoke NOT RUN |
| `F1.2e-grok-build-adapter.md` | In progress; ADR-0055; fake CLI only, spike and smoke NOT RUN |
| `F1.2f-copilot-cli-adapter.md` | In progress; ADR-0056; fake CLI only, spike and smoke NOT RUN |
| `F1.2g-opencode-adapter.md` | In progress; ADR-0057; fake CLI only, spike and smoke NOT RUN |
| `F1.4b-test-command-loop-check.md` | Implemented; ADR-0042 (accepted) |
| `F1.4c-baseline-and-golden-preflight.md` | In progress; ADR-0067 accepted 2026-12-21, amended 2026-12-22; the zero-attempt baseline of `test_command` checks and the golden-patch proof are implemented, the golden Check Result has no event field yet (#204) |
| `F1.6b-tiered-model-ladder.md` | In progress; ADR-0066 accepted 2026-12-21; loop tiers over the existing adapters are implemented (slice 1), the tool-less `model` adapter is not (#203) |

## Phase 2 - Local IDE and vertical slice

| Feature | Spec status |
| --- | --- |
| `F1.6a-shell-loop.md` | Implemented; ADR-0018 |
| `F2.10-human-node.md` | Implemented; ADR-0017 |
| `F2.9-run-store.md` | Implemented; ADR-0019 |
| `F2.5-live-map.md` | Implemented; ADR-0019 (accepted) |
| `F2.5a-desktop-redesign.md` | Implemented (R0-R3); presentation only, no ADR |
| `F2.1-graph-canvas.md` | Implemented (E1, E2.1-E2.3), except the question when Windows ends the session (F2.1c, #524: specified only); ADR-0020, ADR-0021, ADR-0022 (accepted) |
| `F2.2-node-inspector.md` | Implemented through E4.5; ADR-0020, ADR-0021 (accepted) |
| `F2.3-edge-data-mapping-editor.md` | Accepted for implementation; all slices implemented: E6, E5a.1 (engine operations), E5a.2 (Bindings panel), E5a.3 (graph inputs, outputs, hints), E5b.1 (values reducer, run picker) and E5b.2 (edge inspector); ADR-0020, ADR-0023 (accepted) |
| `F2.3-E6-recorded-run-values.md` | Implemented (engine slice E6 and desktop switch, opt-in); ADR-0023 (accepted) |
| `F2.4-graph-validation-ui.md` | Implemented (E3.1, E3.2); ADR-0021 (accepted) |
| `F2.6-run-inspector-overview.md` | Implemented in the renderer (decisions 2026-11-17); gap spec only (overview largely delivered by F2.5/F2.5a/F2.9); no ADR |
| `F2.7-run-inspector-node-detail.md` | Implemented (all sections; `graph_summary` ports and edges as an ADR-0019 amendment) |
| `F2.8-attempt-compare.md` | Implemented: F2.8a (desktop only, no ADR) and F2.8b (`--record-diffs`, ADR-0026 accepted; the Compare diff panel, #84) |
| `F2.11-onboarding-capability-detection.md` | Implemented (Go and desktop); ADR-0025 (accepted); Linux native check recorded, macOS verification pending (#24); registry status partial: the desktop self-check is F2.15 |
| `F2.12-graph-templates.md` | Implemented (four pattern and four domain templates, Go tests and desktop picker); no ADR |
| `F2.1b-graph-editor-v2.md` | Implemented; ADR-0050 |
| `F2.5b-inbox-redesign.md` | Implemented; ADR-0046 |
| `F2.5c-profile-menu-and-light-theme.md` | Implemented; ADR-0047 |
| `F2.5d-command-palette.md` | Implemented; no ADR |
| `F2.5e-new-run-preflight.md` | Implemented; ADR-0049 |
| `F2.5f-settings-redesign.md` | Implemented; no ADR |
| `F2.5g-run-inspector-revised.md` | Implemented; ADR-0072 |
| `F2.5h-profile-name.md` | Implemented; no ADR |
| `F2.5i-settings-default-max-concurrency.md` | Implemented; ADR-0064 amendment |
| `F2.5j-desktop-navigation.md` | Implemented; ADR-0084 |
| `F2.13-repository-list.md` | Implemented; ADR-0063 |
| `F2.14-agent-nodes-in-desktop.md` | Implemented (#495); ADR-0060, ADR-0062 |
| `F2.14a-agent-keys-from-login-shell.md` | Implemented, manual macOS check open (AC9); ADR-0080 |

## Phase 3 - Local Production Ready

| Feature | Spec status |
| --- | --- |
| `F3.1-workspace-isolation.md` | Implemented (opt-in Agent worktree isolation, ADR-0024; event schema 11); real-Codex demo passed once, see `docs/validation/F3.1-real-codex-demo.md` |
| `F3.1-worktree-cleanup.md` | `tarmind runs worktrees` lists and removes what isolated runs left (#554); ADR-0095 accepted 2026-12-31 |
| `F3.2-durable-run-state.md` | Implemented on Linux. Store tests and CLI crash proofs passed on Windows in GitHub Actions run 52798667448. ADR-0027 accepted (JSONL, no SQLite). |
| `F3.4-cancellation-and-timeouts.md` (+ `F3.4a-windows-process-tree-termination.md`) | Done on Linux and macOS (enforced node and run timeouts, `--run-timeout`, cancel and termination events, the API cancel route (ADR-0079) and the orphaned-process record (ADR-0083)); ADR-0028 accepted. Windows is F3.4a, in progress |
| `F3.5-artifact-store-local.md` | Implemented; ADR-0074 accepted (owner, 2026-12-19); opt-in full Shell log as a run-directory artifact (#200); T1-T6 implemented, every criterion met (#369) |
| `F3.7-export.md` | Implemented (`runs export` JSON/CSV, export schema v1; T1-T5, #326, #327); ADR-0075 accepted (owner, 2026-12-20, including its amendments; amendment 2026-12-27 accepted 2026-12-31); evidence source for F3.8-AC1 and F3.10-AC2 |
| `F3.7b-artifact-content-export.md` | Implemented: `runs artifact RUN_ID ARTIFACT_ID --output FILE` (T1, T2); AC11 (Windows) open; scope by #739 D1 = A; the bundle and the content export are F3.7d |
| `F3.7c-run-export-api-and-desktop.md` | Implemented (`GET /runs/{id}/export` and the Run Inspector Export button); ADR-0100 accepted 2026-12-31 |
| `F3.8-secrets-references.md` | Implemented for the `env` provider, Shell nodes (event schema 14; Linux only verified) and Agent login keys (ADR-0101; stand-in CLIs only); Codex secrets and the keychain provider not included; all 18 acceptance criteria ticked; ADR-0029 accepted (shared with F3.9) |
| `F3.9-execution-policy-v0.md` | In progress (F3.9a T1-T7 implemented): `policy_evaluated` and `policy_violation` (schema 14, widened in schema 24) are emitted; Shell `shell`/`commands` are enforced by the launcher, Shell writes are detected per node in audit, and a secret found in a workspace or a scan window that cannot be read blocks the node in enforce; ADR-0029 accepted (shared with F3.8; amended 2026-12-22 for secret violations), ADR-0086 accepted (schema 24, #448) |
| `F3.3-resume-recovery.md` | In progress: `runs resume` and `POST /runs/{id}/resume` implemented (Linux and macOS, T0-T9), both roadmap criteria proven; open owner questions, among them when results of parallel nodes are recorded; ADR-0070 accepted 2026-12-21 (#207) |
| `F3.9f-check-confinement.md` | In progress: T1-T6 implemented (Linux); its CI job is in `ci.yml`, its runs are recorded; AC9 is open because a default Ubuntu 24.04 refuses the run (#736); ADR-0068 accepted 2026-12-21; fail-closed confinement for `test_command` checks, widens F3.9 v0 with credential masking (#205); plan revised 2026-12-30, ADR-0068 amendment accepted 2026-12-31 |
| `F3.9c-requested-permissions-ui.md` | In progress: the read-only route (S1) is implemented; ADR-0039 accepted 2026-12-29; closes the permissions-UI gap of F2.2/F3.9 (#184) |
| `F3.9d-blast-radius-v0.md` | Done: T1-T5 implemented (levels L1-L3 computed by the engine, `approval_requested.blast_radius` in event schema 20, shown in the approval panel and Inbox; reads the permissions and violations F3.9a records); ADR-0078 accepted (#187) |
| `F3.1b-downstream-file-visibility.md` | Implemented on Linux and macOS; ADR-0077 accepted 2026-12-31; opt-in `workspace_view: integrated` gives downstream nodes the run base plus accepted upstream units; no Human views; Windows waits for ADR-0082 (#324); related to #189 (F3.1c) but does not depend on it |
| `F3.10a-usage-tracking.md` | In progress: every Agent attempt records its reported usage (`usage_recorded`, event schema 29, ADR-0107 accepted 2027-01-01, #755) and `runs show` and the run inspector show it (#758); no registered adapter reports usage yet |
| `F3.11-local-diagnostics.md` | Implemented; ADR-0076 accepted; `tarmind diagnostics` writes an allowlisted local health report |
| `F3.13-graph-chat.md` | Draft; ADR-0102 proposed; a chat in the graph editor whose agent proposes a validated draft; four open owner decisions |
| `F3.1c-shell-workspace-isolation.md` | Implemented on Linux and macOS; ADR-0041 accepted; extends ADR-0024 to loop Shell producers in `units` (#189); AC10 open for Windows (#324) |
| `F2.3b-json-field-selection.md` | Implemented (`select`, graph schema v1, event schema 16); ADR-0040 accepted (#185) |

## Release engineering - drafts (not roadmap F-IDs)

| Feature | Spec status |
| --- | --- |
| `REL1-release-engineering.md` | In progress: first step (local unsigned macOS arm64 `.dmg`, `make desktop-package`, #384); ADR-0030 accepted 2026-12-22; the rename to `tarmind` is done (ADR-0092); the rest of #503 is split into the CLI release (AC11-AC16) and the desktop packages (AC17-AC23, not started) |
| `REL2-public-roadmap-status.md` | In progress: `docs/roadmap.json` generated (requirements 1-5), landing side open; ADR-0031 (proposed) |

## Later phases

F3.6, F3.10 and all of F4-F6 have no spec yet. Their
IDs and priorities are tracked in `docs/roadmap.md`; implementation specs are
created when a feature becomes active.

## Rules

A feature spec should describe behavior, not prescribe unnecessary internal structure.

Acceptance criteria must be testable.

Prefer:

```text
CLI returns non-zero exit code for a cyclic graph and identifies the cycle.
```

Avoid:

```text
Validation should be robust and user-friendly.
```

Use `_template.md` for new features.
