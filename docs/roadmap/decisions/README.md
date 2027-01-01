# Roadmap decisions (index)

Decisions are ADRs in `docs/adr/` (one numbering, ADR-0038). This page only
indexes the ones that settle roadmap questions: contradictions between the two
source documents (`docs/reference/full-roadmap-features.md`, the roadmap, and
`docs/reference/full-architecture-plan.md`, the architecture plan) and the
tracking process. Their combined result is `docs/roadmap/canonical-spec.md`.

| Audit decision | Topic | ADR |
| --- | --- | --- |
| D1, D2/D3, D4 | CLI name, node/run states, event names | [ADR-0032](../../adr/0032-canonical-vocabulary-cli-states-events.md) |
| D5, D15 | Graph format, graph version, JSON input | [ADR-0033](../../adr/0033-canonical-graph-format.md) |
| D6 | Agent adapter interface | [ADR-0034](../../adr/0034-canonical-agent-adapter-interface.md) (confirms ADR-0009) |
| D7/D8, D13, D14 | Phase scope precedence, units, blast radius, F2.7 before editor work | [ADR-0036](../../adr/0036-roadmap-scope-precedence.md) |
| D9, D10 | Go + Electron, `cmd/` + `internal/` layout, ownership areas | [ADR-0035](../../adr/0035-stack-and-repository-layout.md) |
| D11 | JSONL run store instead of SQLite | [ADR-0027](../../adr/0027-durable-run-state.md) (accepted 2026-11-26) |
| D12 | Test command as a loop check (gap to close) | [ADR-0037](../../adr/0037-test-command-check-direction.md) |
| Q2-Q10, Q17 | Tracking harness, status vocabulary, traceability | [ADR-0038](../../adr/0038-roadmap-tracking-harness.md) |
| Q13 | ADR-0027 and ADR-0029 accepted; ADR-0028 was to stay proposed until F3.4 closes, then accepted early by the owner on 2026-12-20 (#334 D2) | ADR-0027, ADR-0029, [ADR-0028](../../adr/0028-cancel-timeout-reasons-and-process-ownership.md) (accepted 2026-12-20) |
| D12 follow-up (#183) | Test command Gate kind, loop only (F1.4b) | [ADR-0042](../../adr/0042-test-command-loop-check.md) (accepted 2026-11-27) |
| Q17 (#187) | Human `on_reject: continue` only into graph outputs; approval context | [ADR-0043](../../adr/0043-human-reject-routing-and-gate-context.md) (accepted 2026-11-27) |
| #186, #183, #190 | Event schema 15: run provenance, `test_command`, `executor_abandoned`; canonical-spec §3 | [ADR-0044](../../adr/0044-event-schema-15-run-context.md) (accepted 2026-11-27) |
| #190 | `executor_abandoned` for every cancel cause; event schema 17 (amends ADR-0044, ADR-0028) | [ADR-0061](../../adr/0061-executor-abandoned-for-every-cancel-cause.md) (accepted, owner-delegated) |
| #181 | Shell capture bound; declared outputs complete or failed | [ADR-0045](../../adr/0045-shell-declared-output-completeness.md) (accepted 2026-11-27) |
| #202 | Claude Code adapter: process permissions, trust boundary (Bash off in v1), evidence, CLI flags | [ADR-0051](../../adr/0051-claude-code-process-permissions-and-evidence.md) (accepted 2026-11-27, pending spike) |
| #202 (plan step 9) | Template rules S3/S7 admit the Claude Code adapter; `fix-issue-claude` template | [ADR-0052](../../adr/0052-template-rules-admit-claude-code.md) (accepted 2026-11-29) |
| D14 follow-up (#187) | Blast radius levels v0 (F3.9d) | [ADR-0078](../../adr/0078-blast-radius-levels-v0.md) (accepted) |
| Adoption analysis (#203-#207) | Tier ladder and tool-less model adapter (F1.6b), baseline/golden check preflight (F1.4c), fail-closed check confinement (F3.9f), agentctl v1 import (F0.1a), resume semantics (F3.3) | [ADR-0066](../../adr/0066-tool-less-model-adapter-and-tier-ladder.md), [ADR-0067](../../adr/0067-baseline-and-golden-check-preflight.md), [ADR-0068](../../adr/0068-fail-closed-check-confinement.md), [ADR-0069](../../adr/0069-agentctl-v1-graph-import-mapping.md), [ADR-0070](../../adr/0070-resume-and-recovery-semantics.md) (accepted 2026-12-21; decisions 3 and 6 amended 2026-12-22, F3.3-Q8) |
| Q17 (#184, #185, #189) | Requested permissions UI, JSON field selection, Shell isolation | [ADR-0039](../../adr/0039-requested-permissions-in-desktop.md) accepted 2026-12-29 (read-only view of saved files); [ADR-0041](../../adr/0041-shell-node-workspace-isolation.md) accepted 2026-12-22 (#189 D1 = A: loop Shell units; F3.1c); [ADR-0040](../../adr/0040-json-field-selection-in-bindings.md) accepted 2026-11-29 (selector, graph schema v1, event schema 16; F2.3b) |
| #384 | Distribution channel, Electron shell, `electron-builder` (development-only), no auto-update, signing later; REL1 first step: local macOS arm64 `.dmg` | [ADR-0030](../../adr/0030-distribution-and-release-channels.md) (accepted 2026-12-22) |
| F2.5c | Desktop light theme, theme and language preferences, profile menu (widens the non-goals of F2.5a and F2.5b) | [ADR-0047](../../adr/0047-desktop-light-theme-and-profile-menu.md) (accepted 2026-11-27) |
| #283 (F2.14) | `serve` executes Agent nodes with adapters configured at sidecar start; provider keys from the app's login environment, redacted | [ADR-0060](../../adr/0060-serve-executes-agent-nodes-with-start-configured-adapters.md), [ADR-0062](../../adr/0062-desktop-agent-provider-keys-from-login-environment.md) (accepted 2026-12-03, D2=A, D3=A) |
| #334 (F3.4) | Loopback API cancel route `POST /runs/{id}/cancel`: idempotent, 202, `cancel_requested{source: api}` persisted before acting (D1=A); ADR-0028 accepted (D2=A) | [ADR-0079](../../adr/0079-loopback-api-cancel-route.md) (accepted 2026-12-20, PR #343) |
| #200 (F3.5) | Local artifact store in the run directory; opt-in `--keep-shell-logs`; pruned with the run (D1=A, D2=A) | [ADR-0074](../../adr/0074-local-artifact-store-in-the-run-directory.md) (accepted) |
| F2.5g (PR #260) | Run inspector, revised: the run told as a story; timeline selection and `CheckCard` replace F2.7 FR4 attempt tabs and `CheckResultView` (D1=A), keeping the F2.7 check facts | [ADR-0072](../../adr/0072-run-inspector-as-a-story.md) (accepted 2026-12-19, D2) |
| F3.7 (F3.7-Q2, #335) | Run export format: `runs export` JSON and CSV from the event log, export schema v1; 12 CSV columns; top-level JSON `run.reason` | [ADR-0075](../../adr/0075-run-export-format.md) (accepted 2026-12-20, including its amendments; amendment 2026-12-27 accepted 2026-12-31) |
| F2.5j | Desktop sidebar disclosures and return to the originating view | [ADR-0084](../../adr/0084-desktop-navigation-and-disclosure.md) (proposed) |
| #190 (F3.4 D3) | Owned-process record `processes.jsonl` in the run directory; orphans after a runner crash are reported and terminated only by `runs orphans RUN_ID --terminate`; resume refused while one is alive (Q1-Q5 = A) | [ADR-0083](../../adr/0083-owned-process-record-and-orphans-after-a-crash.md) (accepted 2026-12-22; decision 6 amended 2026-12-22, runner pid 1) |
| F1.6b-Q1, Q2 (#203) | Egress consent for a remote model stays per node (Q1 = A); the tier repetition check also compares the Check Result's reason (Q2 = A) | [ADR-0066](../../adr/0066-tool-less-model-adapter-and-tier-ladder.md) (amended 2026-12-22) |
| F3.9 (#324) | `policy_evaluated.scope_root` accepts a Windows drive path; no new event schema number; `workspace_*` paths unchanged | [ADR-0085](../../adr/0085-windows-scope-root-in-policy-events.md) (accepted) |
| F3.3-Q6, Q7 (#207) | Resume finishes a run with a pending cancel as `cancelled` (Q6 = a); a resumable run also stores graph inputs and the private manifest `resume.json` (Q7.1 = a); a run without `--resumable` is refused (Q7.2 = a) | [ADR-0070](../../adr/0070-resume-and-recovery-semantics.md) (amended 2026-12-22) |
| F3.3-Q9 to Q11 (#207) | A failed node in the log only finishes the run `failed`, also over a pending cancel, which narrows Q6 (Q9 = a); `--approve` / `--reject` decide a waiting human node and, in advance, a pending one or an uncertain one named in `--retry` (Q10 = b, replaces a); a finishing resume checks no value, workspace or integration ref and never moves the ref (Q11 = a) | [ADR-0070](../../adr/0070-resume-and-recovery-semantics.md) (amended 2026-12-23) |
| F3.3-Q12, uncertain worktree (#207) | A run whose nodes all succeeded and that has a graph output without a recorded value is finished `failed` (`graph_output`); in a finishing resume `--retain-worktrees` decides an uncertain unit's worktree | [ADR-0070](../../adr/0070-resume-and-recovery-semantics.md) (amended 2026-12-23) |
| F3.1-Q10 (#324) | Worktree isolation on Windows, accepted in full: short hashed root, Windows-only line-endings rule, no new event schema number, four preflight codes (`case_collision` also on macOS), split W-T1..W-T6 | [ADR-0082](../../adr/0082-workspace-isolation-on-windows.md) (accepted 2026-12-22) |
| #496 (F3.5a) | The complete output of a check: a new derived entry under F3.5 with an opt-in `test_output` producer, spec first; the F1.5 divergence defers to it (D1=A) | [ADR-0099](../../adr/0099-check-output-artifacts.md) (accepted 2026-12-31, #740: flag, limits, baseline) |
| Owner request 2026-12-31 (F3.13) | A graph chat is added to Phase 3, although the source roadmap does not list it; the agent proposes, the engine validates, the person applies | [ADR-0102](../../adr/0102-graph-chat-proposes-a-draft.md) (proposed) |
| #723 (F3.8) | Secrets on Windows: handed over and masked, no file search, enforce refuses the whole run (D1 = A); no green tick for a search not done or done in part, on every system; private new history folder; UTF-16 masked before masking on Windows is complete | [ADR-0029](../../adr/0029-secret-references-and-execution-policy.md), amendment of 2026-12-31 (accepted 2027-01-01) |
| F3.3-Q16 (#712) | A node's result is recorded when the node ends (D1 = A); a finished isolated unit that waits for its turn at a crash counts as unfinished and is done again; after a recorded failure a crashed run can only be finished as failed | [ADR-0106](../../adr/0106-record-a-node-result-when-the-node-ends.md) (accepted 2027-01-01) |
| #716 (F3.3) | A live runner on Windows is seen by a second lock file, held until the process ends (D1 = A); a missing lock file is refused; a closed console window pauses the run, switched on together with resume; a history on a network drive is refused | [ADR-0083](../../adr/0083-owned-process-record-and-orphans-after-a-crash.md), amendment of 2026-12-31 (accepted 2027-01-01) |

New roadmap decisions: create an ADR with `scripts/new-adr.sh <slug>`, then add a
row here and update `canonical-spec.md` if the decision changes it.
