# Architectural Decision Records

Use an ADR for decisions that are expensive to reverse or that change a durable contract.

Examples:

- YAML library and strictness policy if it becomes a public parsing contract;
- event storage model;
- graph version/hash semantics;
- workspace isolation strategy;
- local/cloud trust boundary;
- persistence technology;
- process sandbox strategy.

Do not create ADRs for ordinary implementation details.

Number ADRs sequentially and keep superseded decisions rather than rewriting history.

ADRs before 0092 say AgentPlane and `agentplane`, the working name of Tarmind and `tarmind` until [ADR-0092](0092-rename-to-tarmind.md).

F1.4: [ADR-0012 - Deterministic Gate node and restricted comparison command](0012-gate-node-contract.md).

F1.5: [ADR-0013 - Versioned Check Result and typed trace retrieval](0013-check-result-contract.md).

F1.6: [ADR-0014 - Bounded node-local correction attempts](0014-bounded-node-correction-loop.md).

F1.7: [ADR-0015 - Static units, Return Envelopes and immutable acceptance](0015-return-envelope-and-unit-acceptance.md).

F1.8: [ADR-0016 - Git-observed changed-files scope checking](0016-changed-files-scope-check.md).

F1.4b: [ADR-0042 - Test command as a loop check](0042-test-command-loop-check.md) (accepted 2026-11-27).

Phase 2 vertical slice (accepted):
[ADR-0017 - Human node and local approval](0017-human-node-and-local-approval.md),
[ADR-0018 - Correction loop for Shell producers](0018-shell-node-correction-loop.md),
[ADR-0019 - Local JSONL run store and loopback API](0019-local-run-store-and-loopback-api.md).

Graph editor (ADR-0020 to ADR-0022 accepted, ADR-0023 accepted; plan `docs/superpowers/plans/2026-11-14-graph-editor.md`):
[ADR-0020 - Graph edit operations on the YAML tree](0020-graph-edit-operations.md),
[ADR-0021 - Local graph document API and write trust](0021-local-graph-document-api-and-write-trust.md) (amended 2026-12-28 by the owner, #505 D1 = A: main registers held graph files again after a restart),
[ADR-0022 - Canvas layout stored in `metadata.layout`](0022-graph-layout-metadata.md),
[ADR-0023 - Recorded run values for edge inspection](0023-recorded-run-values.md)
(accepted; recording is opt-in, off by default).

F2.8 Attempt Compare (accepted 2026-11-19 for the F2.8b engine capture; opt-in `--record-diffs`):
[ADR-0026 - Attempt diff capture for Attempt Compare](0026-attempt-diff-capture.md).

Onboarding (accepted): [ADR-0025 - Read-only capability report on the loopback API](0025-capability-report.md).

Phase 3:
[ADR-0024 - Workspace isolation with Git worktrees and deterministic integration](0024-workspace-isolation-with-git-worktrees.md)
(accepted; real-Codex sandbox spike passed; implemented by F3.1, with a real-Codex run recorded in
`docs/validation/F3.1-real-codex-demo.md`).
[ADR-0082 - Workspace isolation (Git worktrees) on Windows](0082-workspace-isolation-on-windows.md) (F3.1; accepted 2026-12-22 by the owner, W-T1 and W-T2 implemented; D2 = B on #324; amends the platform scope of ADR-0024).

F3.2 durable run state (accepted 2026-11-26):
[ADR-0027 - Durable run state on an append-only JSONL log](0027-durable-run-state.md).

F3.4 cancellation and timeouts (ADR-0028 accepted 2026-12-20 by the owner, #334 D2):
[ADR-0028 - Cancel and timeout reasons, cross-platform process ownership](0028-cancel-timeout-reasons-and-process-ownership.md),
amended by [ADR-0059 - Process liveness is judged per thread](0059-process-liveness-judged-per-thread.md) (accepted 2026-12-02 by the owner, #278; amended 2026-12-22, #412),
amended by [ADR-0061 - executor_abandoned for every cancel cause (event schema 17)](0061-executor-abandoned-for-every-cancel-cause.md) (accepted, owner-delegated, #190);
extended by [ADR-0079 - Loopback API cancel route](0079-loopback-api-cancel-route.md) (accepted 2026-12-20, PR #343; #334 D1 = A: `POST /runs/{id}/cancel`, `user_cancel` persisted before acting);
D3 (accepted 2026-12-22 by the owner, Q1-Q5 = A; tasks O1-O7 implemented; no `runs resume` command calls O6 yet): [ADR-0083 - Owned-process record and orphans after a runner crash](0083-owned-process-record-and-orphans-after-a-crash.md) (#190; extends ADR-0027 and ADR-0028; amendment of 2026-12-31 for a live runner on Windows accepted 2027-01-01 by the owner, #716 D1 = A, not implemented).

F3.8 secret references and F3.9 execution policy (accepted 2026-11-26; F3.9 not implemented):
[ADR-0029 - Secret references and execution policy v0](0029-secret-references-and-execution-policy.md) (amended 2026-12-22 for secret violations, #414; 2026-12-26 for the `test_command` Gate launch and the forms of a redacted value; 2026-12-27 for `paths.write` of an isolated Agent, F3.9a T7; 2026-12-31 for the search of a resumed run, #722, accepted 2027-01-01 by the owner),
[ADR-0085 - Windows drive paths in the policy scope root](0085-windows-scope-root-in-policy-events.md) (F3.9, #324; accepted 2026-12-22 by the owner),
[ADR-0086 - Fail closed on an unobserved scan window; event schema 24 for the widened policy_violation](0086-fail-closed-on-an-unobserved-scan-and-schema-24.md) (F3.9, #448; accepted 2026-12-23 by the owner, decisions 1 and 2 = A; amends ADR-0029).

F3.7 run export JSON/CSV (accepted 2026-12-20 by the owner, including the amendments of decisions 3 and 5; amended 2026-12-27 for resumed runs, #207, accepted 2026-12-31 by the owner, #740):
[ADR-0075 - Run export format: JSON and CSV from the event log](0075-run-export-format.md).

Owner-decision gaps (Q17, 2026-11-26):
[ADR-0039 - Requested permissions in the desktop](0039-requested-permissions-in-desktop.md) (F3.9c; accepted 2026-12-29, confirmed by merging),
[ADR-0040 - JSON field selection in data bindings](0040-json-field-selection-in-bindings.md) (F2.3b),
[ADR-0041 - Workspace isolation for Shell nodes](0041-shell-node-workspace-isolation.md) (F3.1c; accepted 2026-12-22, #189 D1 = A; extends ADR-0024 and amends ADR-0015).

F3.1b downstream file visibility (accepted 2026-12-31 by the owner, #740; opt-in, no Human views):
[ADR-0077 - Downstream view of integrated units](0077-downstream-view-of-integrated-units.md).

F2.10: [ADR-0043 - Human reject routing and approval context](0043-human-reject-routing-and-gate-context.md) (accepted 2026-11-27).

Release engineering:
[ADR-0030 - Distribution channels, desktop shell and release tooling](0030-distribution-and-release-channels.md)
(accepted 2026-12-22 by the owner, #384; REL1 first step: local macOS arm64 `.dmg`),
[ADR-0031 - Public roadmap status feed and landing synchronization](0031-public-roadmap-status-feed.md) (proposed).

Roadmap decisions from the 2026-11-25 audit (accepted 2026-11-26; index in
`docs/roadmap/decisions/README.md`):
[ADR-0032 - Canonical vocabulary: CLI name, state model and event names](0032-canonical-vocabulary-cli-states-events.md),
[ADR-0033 - Canonical graph format, graph version and JSON input](0033-canonical-graph-format.md),
[ADR-0034 - Canonical Agent adapter interface](0034-canonical-agent-adapter-interface.md),
[ADR-0035 - Runtime stack and repository layout](0035-stack-and-repository-layout.md),
[ADR-0036 - Roadmap precedence for phase scope; units, blast radius and ordering](0036-roadmap-scope-precedence.md),
[ADR-0037 - Direction: a test command as a loop check](0037-test-command-check-direction.md),
[ADR-0038 - Roadmap tracking harness](0038-roadmap-tracking-harness.md).

Follow-ups to the audit (accepted 2026-11-27, implemented; ADR-0042 is listed above):
[ADR-0044 - Event schema 15: run provenance, test_command checks and abandoned executors](0044-event-schema-15-run-context.md) (F2.9, F3.6, F1.4b, F3.4),
[ADR-0045 - Bounded Shell capture and complete declared outputs](0045-shell-declared-output-completeness.md) (F0.5, amends ADR-0005).

Desktop presentation:
[ADR-0046 - The Inbox triage queue replaces the Dashboard](0046-inbox-replaces-dashboard.md) (F2.5b),
[ADR-0047 - Desktop light theme and profile menu](0047-desktop-light-theme-and-profile-menu.md) (F2.5c),
[ADR-0048 - Welcome and setup as a four-step setup](0048-four-step-setup.md) (F2.11, F2.12; proposed 2026-11-27),
F2.11: [ADR-0087 - First start: the whole window, once, with agents connected in place](0087-first-start-full-window-once.md) (accepted 2026-12-27 by the owner; amends ADR-0048).
[ADR-0049 - New run with a live preflight](0049-new-run-with-preflight.md) (F2.5e),
[ADR-0050 - Graph editor v2 layout](0050-graph-editor-v2.md) (F2.1b; proposed 2026-11-27),
[ADR-0072 - Run inspector, revised: the run told as a story](0072-run-inspector-as-a-story.md) (F2.5g; proposed 2026-11-29; accepted 2026-12-19, D2; amended 2026-12-19, D1: timeline selection and `CheckCard` replace F2.7 FR4 attempt tabs and `CheckResultView`, with the F2.7 check facts kept (2026-12-20); numbered 0051 before the merge with `main`; renumbered to 0072 to avoid a clash with another open PR),
[ADR-0084 - Desktop navigation and disclosure](0084-desktop-navigation-and-disclosure.md) (F2.5j; proposed 2026-12-22; published as ADR-0081 in #406 and renumbered, because that number was taken).

F1.2b: [ADR-0051 - Claude Code adapter: process permissions and evidence](0051-claude-code-process-permissions-and-evidence.md) (accepted 2026-11-27, pending spike),
[ADR-0052 - Template safety rules admit the Claude Code adapter](0052-template-rules-admit-claude-code.md) (F2.12, F1.2b; accepted 2026-11-29),
[ADR-0058 - Agent environment_refs must be redacted](0058-agent-environment-refs-must-be-redacted.md) (F1.2b; accepted 2026-11-30 by the owner),
[ADR-0081 - Claude Code adapter: authentication with a Claude account token](0081-claude-code-account-token-authentication.md) (F1.2b; #382 owner decisions accepted 2026-12-22, pending spike; amends ADR-0051 D3/D6/Alternative D and the `claude` row of ADR-0062 decision 2).

F1.2d: [ADR-0053 - Cursor CLI adapter: process permissions and evidence](0053-cursor-cli-process-permissions-and-evidence.md) (accepted 2026-11-30: the owner accepted D1-D5 = A on #263; protocol details pending spike).

F1.2c: [ADR-0054 - Gemini CLI adapter: process permissions and evidence](0054-gemini-cli-process-permissions-and-evidence.md) (accepted 2026-11-30: owner accepted D1-D5 = A on #262; protocol pending spike).

F1.2e: [ADR-0055 - Grok Build adapter: process permissions and evidence](0055-grok-build-process-permissions-and-evidence.md) (accepted 2026-11-30: owner accepted D1-D4 = A on #264; protocol pending spike).
F1.2f: [ADR-0056 - GitHub Copilot CLI adapter: process permissions and evidence](0056-copilot-cli-process-permissions-and-evidence.md) (accepted 2026-11-30: owner accepted D1-D4 = A on #265; protocol pending spike).

F1.2g: [ADR-0057 - OpenCode adapter: process permissions and evidence](0057-opencode-process-permissions-and-evidence.md) (accepted 2026-11-30: owner accepted D1-D4 = A on #266; protocol pending spike).

F2.13: [ADR-0063 - Main-process repository routes and the sidecar's repository set](0063-main-process-repository-routes.md) (accepted 2026-12-03 by the owner, #286 decision 1=A; builds on ADR-0019 and ADR-0021 without amending them).
F2.14: [ADR-0060 - `serve` executes Agent nodes with adapters configured at sidecar start](0060-serve-executes-agent-nodes-with-start-configured-adapters.md) (amends ADR-0019, ADR-0025 decision 4 and ADR-0058 decision 5; accepted 2026-12-03 by the owner, #283 D3=A),
[ADR-0062 - Provider keys for desktop-started agent runs come from the login environment](0062-desktop-agent-provider-keys-from-login-environment.md) (accepted 2026-12-03 by the owner, #283 D2=A),
amended by [ADR-0080 - The desktop reads missing agent environment names from the login shell](0080-desktop-agent-keys-from-the-login-shell.md) (accepted 2026-12-22 by the owner, #385 decisions 1-3 = A; F2.14a).
F2.5e: [ADR-0064 - Per-run max concurrency, lower-only](0064-per-run-max-concurrency.md) (accepted 2026-12-03: owner decision-maker took D1 = A and D2 = A on #209; slice A reports `engine.max_concurrency`, the `POST /runs` field and an event schema bump follow; 18 went to F3.5, amendment 2026-12-19; amendment 2026-12-20 for F2.5i, #360: the desktop sets the flag from Settings, bounded to the logical CPU cores; the engine is unchanged).
F2.5e follow-up (#211): [ADR-0073 - Validate reports uncommitted-file counts for shared Agent workspaces](0073-validate-reports-uncommitted-workspace-counts.md) (accepted 2026-12-03: owner ticked D1 = A and D2 = A on #211; amends ADR-0021).

F3.5: [ADR-0074 - Local artifact store in the run directory](0074-local-artifact-store-in-the-run-directory.md) (accepted 2026-12-19; #200 D1=A opt-in `--keep-shell-logs`, D2=A pruned with the run; extends ADR-0011, ADR-0019 and ADR-0027).

Development tooling:
[ADR-0065 - ReviewWarrior sends pull request content to the Anthropic API](0065-review-warrior-sends-pull-request-content-to-anthropic.md) (withdrawn 2026-12-28: ReviewWarrior was removed).
F2.10: [ADR-0071 - F2.10 completion: attempt diff in the approval panel, blast radius moved to F3.9d](0071-f2-10-completion-diff-in-approval-panel.md) (accepted 2026-11-29; numbered 0051 before the merge with `main`; renumbered to 0071 to avoid a clash with another open PR).
F3.11: [ADR-0076 - Local diagnostics bundle: an allowlisted JSON file written by a CLI command](0076-local-diagnostics-bundle.md) (accepted 2026-12-29; builds on ADR-0025 and ADR-0027).
F3.9d: [ADR-0078 - Blast radius levels v0](0078-blast-radius-levels-v0.md) (accepted 2026-12-18; builds on ADR-0071; amendment of 2026-12-31 on `network: on` accepted 2027-01-01, #733 D1 = A).

Adoption analysis against `agent-control-plane` (2026-11-27; all accepted by the owner 2026-12-21 in PR #208, none implemented):
[ADR-0066 - Tool-less model adapter and tier ladder in the correction loop](0066-tool-less-model-adapter-and-tier-ladder.md) (F1.6b, #203),
[ADR-0067 - Baseline and golden preflight for loop checks](0067-baseline-and-golden-check-preflight.md) (F1.4c, #204),
[ADR-0068 - Fail-closed confinement for test_command checks](0068-fail-closed-check-confinement.md) (F3.9f, #205; amendment 2026-12-30 accepted 2026-12-31 by the owner, #740: Landlock for the credential list, a private localhost, the policy entry),
[ADR-0069 - Importing agentctl YAML v1 graphs into schema v0](0069-agentctl-v1-graph-import-mapping.md) (F0.1a, #206),
[ADR-0070 - Resume and recovery semantics for interrupted runs](0070-resume-and-recovery-semantics.md) (F3.3, #207; accepted 2026-12-21; decisions 3, 4 and 6 amended 2026-12-22, F3.3-Q6 to Q8: a pending run cancel is finished `cancelled`, a resumable run stores its launch context, a run without `--resumable` and an uncertain node without `--retry` refuse the resume; decisions 3, 4 and 5 amended 2026-12-23, F3.3-Q9 to Q11: a failed node only finishes the run `failed`, also over a pending run cancel, `--approve` / `--reject` decide a waiting human node and one that has yet to ask (Q10 = b), and a finishing resume checks no value, workspace or ref and leaves the ref; F3.3-Q12: a run whose nodes all succeeded and that has a graph output without a recorded value is finished `failed`; an uncertain unit's worktree in a finishing resume follows `--retain-worktrees`; decisions 3 and 7 amended 2026-12-24, F3.3-Q14 and Q15: `--retry` is refused while what an abandoned node run changed outside its scope still differs from its baseline and those facts raise a later approval level, and secret values are not compared between the two processes, which only warns; decision 3 amended 2026-12-27: a node that the execution policy had blocked in enforce mode is not run again, `E_RESUME_POLICY_BLOCKED`; decision 3 amended 2026-12-31, F3.3-Q13, accepted 2027-01-01 (#713 D1 = A): a graph output without a recorded value finishes the run `failed` also while nodes are unfinished).

F2.14: [ADR-0088 - Connect an agent found on PATH after a native confirmation](0088-connect-an-agent-found-on-path.md) (accepted 2026-12-27 by the owner).

F2.12: [ADR-0089 - Agent templates name no agent; the person's choice fills it in](0089-agent-templates-name-no-agent.md) (accepted 2026-12-27 by the owner; amends ADR-0052 and ADR-0087 decision 7).
F2.5a: [ADR-0090 - The desktop app is English only](0090-desktop-app-is-english-only.md) (accepted 2026-12-28 by the owner).
F3.4, F3.3: [ADR-0091 - A hangup interrupts a resumable run instead of cancelling it; event schema 25](0091-hangup-interrupts-a-resumable-run.md) (accepted 2026-12-28 by the owner, #533, option A in all three choices; amends ADR-0027, ADR-0028 and ADR-0070).
REL1: [ADR-0092 - The product, command and module are named Tarmind](0092-rename-to-tarmind.md) (accepted 2026-12-29 by the owner, #500; removes `AGENTPLANE_CODEX_BIN`, #544; amends ADR-0025 and ADR-0060).
F0.6: [ADR-0093 - An attempt records its own duration; event schema 26](0093-attempt-own-duration-and-schema-26.md) (accepted 2026-12-29 by the owner, #534, D1 = A; follows #511).
F3.9b: [ADR-0094 - Landlock confines the writes of a Shell node](0094-landlock-confines-shell-writes.md) (accepted 2026-12-29; amends ADR-0029).
F3.1: [ADR-0095 - A command that lists and removes the worktrees and refs runs left](0095-cleanup-of-run-worktrees-and-refs.md) (accepted 2026-12-31 by the owner, #740; #554; follows ADR-0076 decision 6; amendment of 2026-12-31 for Windows accepted 2027-01-01 by the owner, #702 D1 = A, step W-C1 implemented).
F3.9b: [ADR-0096 - `network: off` starts a Shell step in its own namespaces](0096-network-off-starts-a-shell-step-in-its-own-namespaces.md) (accepted 2026-12-31 by the owner, #740; amends ADR-0029).
F3.3a: [ADR-0097 - Resume in the desktop app](0097-resume-in-the-desktop-app.md) (accepted 2026-12-31 by the owner, #740; amends ADR-0070 on the desktop control).
REL1: [ADR-0098 - Linux desktop packages keep the Chromium sandbox](0098-linux-desktop-packages-and-chromium-sandbox.md) (proposed, #503).
F3.5a: [ADR-0099 - Opt-in artifacts of the complete output of a test command check](0099-check-output-artifacts.md) (accepted 2026-12-31 by the owner, #740; #496; amends ADR-0070).
F3.7c: [ADR-0100 - Run export route and desktop save path](0100-run-export-route-and-desktop-save.md) (accepted 2026-12-31 by the owner, #740).
F3.8: [ADR-0101 - Secret references on Agent nodes](0101-secret-references-on-agent-nodes.md) (accepted 2026-12-31 by the owner, #740; amends ADR-0029).
F3.8 on Windows: amendment of 2026-12-31 to [ADR-0029](0029-secret-references-and-execution-policy.md) (accepted 2027-01-01 by the owner, #723 D1 = A).
F3.13: [ADR-0102 - Graph chat: an installed agent proposes a graph draft](0102-graph-chat-proposes-a-draft.md) (proposed 2026-12-31; amends ADR-0021, ADR-0036 and ADR-0060 when accepted).
F2.12: [ADR-0104 - Editor start screen with template cards, and a template with two agents](0104-editor-start-screen-and-two-agent-template.md) (proposed 2026-12-31; amends F2.12 rule S7).
F2.5j: [ADR-0105 - Collapsible side menu and framed content](0105-collapsible-side-menu-and-framed-content.md) (proposed 2026-12-31; refines ADR-0102 and ADR-0103).
F3.3: [ADR-0106 - A node's result is recorded when the node ends, not when its batch ends](0106-record-a-node-result-when-the-node-ends.md) (accepted 2027-01-01 by the owner, #712; not implemented; amends ADR-0004 and ADR-0024).
F3.10a: [ADR-0107 - An event records the usage of every Agent attempt; event schema 29](0107-record-usage-per-agent-attempt.md) (accepted 2027-01-01, #737 D1 = A; #755; amends ADR-0075).
F3.10b: [ADR-0108 - A link to the provider's billing page instead of an API balance](0108-link-to-the-provider-billing-page.md) (accepted 2027-01-01 by the owner, #759 D1 = C; implemented, two addresses to be confirmed).
F1.1: [ADR-0109 - Capabilities v1: streaming, structured output and usage in GET /capabilities](0109-capabilities-v1-in-the-capability-report.md) (accepted 2027-01-01; amends ADR-0025 and the F1.2 adapter specs).
F1.2: [ADR-0110 - A second mode of the Codex adapter: `codex app-server`](0110-codex-app-server-mode.md) (accepted 2027-01-01 by the owner, #225; not implemented, coding starts only after a try with the real Codex; amends ADR-0010, ADR-0011, ADR-0017 and ADR-0078).
