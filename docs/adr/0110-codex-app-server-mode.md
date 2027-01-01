# ADR-0110 - A second mode of the Codex adapter: `codex app-server`

**Status:** proposed
**Date:** 2026-12-31
**Feature:** F1.2 (#225). It is a mode of the existing adapter, so it needs no new feature ID
**Amends when accepted:** [ADR-0010](0010-codex-process-and-observed-evidence.md) (invocation, login and approval policy,
for the new mode only), [ADR-0011](0011-bounded-normalized-progress.md) (one status code; command text in an approval
request), [ADR-0017](0017-human-node-and-local-approval.md) (an Agent node may ask, more than once per node run),
[ADR-0078](0078-blast-radius-levels-v0.md) (a level on an Agent's question)
**Builds on:** [ADR-0028](0028-cancel-timeout-reasons-and-process-ownership.md),
[ADR-0029](0029-secret-references-and-execution-policy.md), [ADR-0034](0034-agent-adapter-interface.md),
[ADR-0060](0060-serve-executes-agent-nodes-with-start-configured-adapters.md),
[ADR-0070](0070-resume-and-recovery-semantics.md), [ADR-0083](0083-owned-process-record-and-orphans-after-a-crash.md),
[ADR-0101](0101-secret-references-on-agent-nodes.md)

## What the owner decided

In #225 the owner ticked two options:

- **D1 = A:** app-server is a second mode of the same adapter. `exec` stays the default until app-server has passed a
  smoke test.
- **D2 = A:** approvals from Codex become `waiting_human` through the approval events of ADR-0017. Decisions by policy
  come only later, with F3.9.

**Everything else in this document is assumed, not confirmed by the owner.** The choices that matter most are repeated
under "Questions for the owner".

**Changed after review (2027-01-01), still open to the owner:** decision 7 now records level L3 on a question, declines
command questions of isolated nodes, and requires a time limit. See question 7.

## Context

The adapter runs `codex exec --json` with approval policy `never`. Codex cannot ask anybody anything, usage is not
read, and the final answer arrives in a file. `codex app-server` is the interface that Codex documents for rich
clients: JSON messages over stdin and stdout, with threads, turns, items, token usage and requests for approval.

Sources, read on 2026-12-31: the app-server page (<https://learn.chatgpt.com/docs/app-server>) and the repository
`openai/codex` at tag `rust-v0.180.0` (the latest stable release, published 2026-12-23, commit `3faccb32`; Apache-2.0).
Paths below are in that tag. No Codex was started, so nothing here is confirmed by a run.

| Fact in 0.180.0 | Where | What follows |
| --- | --- | --- |
| Messages are one JSON object per line, without the `jsonrpc` member. `initialize`, then `initialized`, come first. | `app-server-protocol/src/rpc.rs`; page | decision 3 |
| The answer to `initialize` has a user agent, `codexHome` and the platform. It has no protocol version. | `src/protocol/v1.rs` | the CLI version is the only pin (decision 3) |
| "Each output is specific to the Codex version you ran" (schema generation). | page | decision 4 |
| `exec` has `--ignore-user-config` and `--ignore-rules`. `app-server` has neither; it loads with the default overrides. | `exec/src/cli.rs`, `cli/src/main.rs` | a private `CODEX_HOME` (decision 5) |
| `thread/start` with a writable sandbox saves the project as trusted in `$CODEX_HOME/config.toml`, unless a trust level is already set. A trusted project's `.codex` configuration and rules are loaded. | `app-server/src/request_processors/thread_processor.rs`, `config/src/loader/mod.rs` | trust is set to `untrusted` (decision 5) |
| `CODEX_HOME` must not be below the system temporary directory, or Codex does not create its helper programs. | `arg0/src/lib.rs` | place of the private directory (decision 5) |
| `CODEX_API_KEY` is not read by `app-server`. `account/login/start` takes a key, and the credential store `ephemeral` keeps it in memory. | `app-server/src/lib.rs`, `login/src/auth/manager.rs`, `config/src/types.rs` | login (decision 5) |
| Approval requests may go to a person or to a reviewing model. The schema says that eligible sessions default to `auto_review`, the model. | `src/protocol/v2/shared.rs` | the reviewer is pinned to `user` (decision 7) |
| With policy `on-request`, an accepted command that asked for more rights runs without the Codex sandbox. | `core/src/tools/orchestrator.rs` | what a person is told (decision 7) |
| On stdio the server ends when its input closes. | `app-server/src/lib.rs` | normal end (decision 2) |

## Decision

### 1. The mode is runner configuration

- `run` and `serve` take `--codex-mode exec|app-server`. The default is `exec`. The flag needs `--codex-bin`, as
  the OpenCode model flag needs its binary. Any other value is a usage error (exit 2).
- The graph does not name the mode. A graph with `adapter: codex` runs in both, and its hash does not change.
- As in ADR-0060, the mode is fixed when the process starts. No API route reads it from a request or changes it.
- The adapter ID stays `codex`. `node_evidence` gets an optional `adapter_mode` (`app-server`; absent means `exec`),
  so the log shows which mode ran. A run never changes from one mode to the other: a failure in `app-server` is a
  failure, not a reason to try `exec`.
- `exec` stays the default until the smoke test (plan, S8) is recorded in `docs/validation/`. Changing the default is
  then a separate owner decision.

### 2. One server for each call

Each adapter call starts one server, one thread and one turn, and ends the server. A correction attempt starts a new
one, with the feedback in its prompt, as today.

- The command is `codex -c ... app-server --stdio`. The daemon, sockets, WebSocket and remote control are not used, so
  there is no listener and no shared process.
- The process is started through `cliproc` and `proctree`: own process group, ADR-0028 termination, a line in
  `processes.jsonl` (ADR-0083), stderr discarded.
- After `turn/completed` the adapter closes stdin and waits up to 5 s. If the server is still there, its tree is
  terminated. That does not fail a completed turn, but a tree that cannot be emptied does (`codex_shutdown`).
- Git evidence is taken after the tree is gone.

One server per run would save start time, but nodes of one run differ in workspace, environment and login, and one
stopped node would have to leave the server alive for the others.

### 3. Handshake and version

1. `Detect` reads `codex --version` as today and looks for `--stdio` in `codex app-server --help`.
2. The version must be in a list compiled into the adapter. It starts with one entry, the version of the committed
   protocol types. **An unknown version is refused** with `codex_protocol_version`; the message names the found version,
   the supported ones and `--codex-mode exec`. A newer version is not guessed to be compatible.
3. `initialize` sends the client name `tarmind`, its version and no experimental capability. The answer must name the
   private `CODEX_HOME`; otherwise the call fails.
4. The adapter turns off the notifications it never uses (`optOutNotificationMethods`): message, reasoning and output
   deltas, plan and diff updates.
5. `thread/start` must answer with the values that were asked for: working directory, approval policy, reviewer,
   sandbox type, no network access and no extra writable root. **Any difference fails the call before a turn starts.**
   Managed settings of a company can change these values; then the mode refuses to run.
6. The handshake has 30 s in total. A turn has no limit of its own; `timeout_seconds` of the node applies.

Reading rules: an unknown notification, item type or member is skipped. A broken line, an answer to an unknown request
ID, a second answer to one request and a line over 1 MiB fail the call with `codex_protocol`. An over-long line cannot
be skipped as in `exec`, because it may be a request that waits for an answer.

### 4. Protocol types

- The repository holds an **excerpt** of the JSON Schema that `codex app-server generate-json-schema` writes: only the
  methods this ADR uses and the definitions they refer to, with the version, a digest of the source and the Apache-2.0
  notice. The full bundle is about 0.8 MB and mostly unused.
- A Go program in `scripts/` makes both files: the excerpt from a full bundle, and the Go types from the excerpt. It
  uses only the standard library (`encoding/json`, `go/format`). No Node, no new dependency, nothing at run time.
- `make check` makes the Go types again from the committed excerpt and fails on any difference. It needs no Codex.
- `make codex-protocol CODEX_BIN=...` runs the real generator and writes the excerpt again. It is run by hand when a
  version is added. CI has no Codex, so the acceptance criterion "zero diff on the pinned version" has two
  halves: the types on every check, the excerpt at each version change, with the output recorded in `docs/validation/`.
- Adding a version whose excerpt is the same adds one entry to the list. A different excerpt needs a review of the
  mapping.

### 5. Configuration and login

The mode is meant to give Codex the same limits as `exec` does today, by other means. S5 has to confirm it:

| Setting | `exec` | `app-server` |
| --- | --- | --- |
| User configuration and rules | two flags | a private, empty `CODEX_HOME` for each call |
| Project configuration and rules | user configuration ignored; project not verified (ADR-0010) | the workspace is set to `untrusted` in the `config` of `thread/start` |
| Sandbox | `workspace-write` | `workspace-write`, no extra roots, network access off, in `thread/start` and `turn/start` |
| Session | `--ephemeral` | `ephemeral: true` |
| Answer format | `--output-schema` file | `outputSchema` of `turn/start`, the same schema |
| Environment | `environment_refs` only | the same, without the login key; `CODEX_HOME` is set by the adapter |

- The private directory has mode 0700 and lies in the user's cache directory, outside the workspace and the system
  temporary directory. The composition root supplies the parent. It is removed after the call. After a crash a
  directory can remain; it holds no key, and the next call removes it once no process holds its lock.
- **Login is by API key only.** The node names `OPENAI_API_KEY` or `CODEX_API_KEY` in `environment_refs`, and ADR-0058
  requires it to be redacted. The adapter takes it out of the server's environment and sends it with
  `account/login/start`, with the credential store set to `ephemeral`. Without a key the call fails with
  `codex_environment` before a thread starts, and so does a node that names `CODEX_HOME`.
- A saved ChatGPT login stays with `exec`. It lives in the user's `CODEX_HOME`, together with the configuration this
  mode must not load, and Codex renews it there; a copy could make the user's own login invalid.
- `secret_env` on a Codex node stays refused (ADR-0101 decision 7).

### 6. Mapping

| Codex | Tarmind |
| --- | --- |
| `thread/started`, `turn/started`, `turn/completed` | `status`: `session_started`, `turn_started`, `turn_completed` |
| completed `agentMessage` | `text_delta` with the whole text, as in `exec` |
| `commandExecution` started, completed | `command_started`, `command_finished` with ID, status and exit code |
| `mcpToolCall` started, completed | `tool_call_started`, `tool_call_finished` with ID, tool name and status |
| completed `fileChange` | `file_changed`, provenance `reported` |
| `reasoning`, plans, command text and output, diffs, every other item | nothing |
| `error` with `willRetry: true` | nothing; the turn goes on |
| `turn/completed` with `completed` | the last completed `agentMessage` is the answer; the checks of `exec` apply to it |
| `turn/completed` with `failed` or `interrupted` | the call fails with `codex_process_exit`; the vendor text is withheld |
| the stream ends without `turn/completed` | the call fails, also if an answer was seen |

- **Changed files** come from Git, as today. `fileChange` items are progress, never evidence.
- **Usage:** the last `thread/tokenUsage/updated` of the thread, member `total`: `inputTokens` and `outputTokens`. One
  thread serves one call, so the total is that of the call. It is returned with an error too, so a failed or cancelled
  attempt keeps what was reported. Cached and reasoning counts have no place in the neutral type, and the protocol has
  no cost here; both stay unknown. Recording it depends on ADR-0107 (proposed) and #756.
- IDs of threads, turns and items are not stored, except the item ID that progress already carries.

### 7. Approvals

**When Codex may ask.** The approval policy is `on-request` only if a person can answer, by the test that human nodes
use: `run` on an interactive terminal, or `serve`. Otherwise it is `never`, and Codex refuses by itself what the
sandbox does not allow, exactly as in `exec`. `--approve` and `--reject` name human nodes only; an answer
given in advance to a question nobody has seen is not accepted for an Agent. The reviewer is always `user`: a model
does not decide (AGENTS.md rule 5).

**Which requests exist, and what happens to each:**

| Request | Handling |
| --- | --- |
| `item/commandExecution/requestApproval`, kind `command` | asked, if the conditions below hold |
| the same with a network context, or another or unknown kind | declined |
| `item/fileChange/requestApproval` | asked if every path is inside the workspace and outside `.git` and `.codex`; otherwise, or with `grantRoot`, declined |
| `item/permissions/requestApproval` | declined: an empty grant for this turn |
| `mcpServer/elicitation/request` | declined |
| `item/tool/requestUserInput`, `item/tool/call`, token refresh, attestation, the two old approval methods | answered with a "not supported" error |
| an unknown request | answered with that error, and the call fails with `codex_protocol` |

**An approval never widens anything silently:**

- The question says what it means, in words of the engine: "Codex asks to run this command outside its sandbox. It can
  then write where you can write and use the network. The answer counts for this command only."
- The only answers sent are `accept` and `decline`. The answers that cover a session, change the rules or change the
  network policy are never sent, and the proposals for them are not shown.
- A node whose effective policy restricts `network` or `paths.write` is never asked about a command; the request
  is declined, in audit and in enforce mode. Codex does not say how far such a command reaches, so the limit wins.
- A node with `isolation: worktree` is never asked about a command either, with or without a policy; the request is
  declined in this version. Outside the Codex sandbox the command could write to the source repository or to the `.git`
  directory that the worktree shares with it, which is what isolation is meant to keep apart. *(Changed after review.)*
- A command is asked only if the person can see all of it: it must be present and fit in one context value (1024
  bytes). A longer one is declined. The same holds for the list of paths of a file change.
- `allowed_paths` keeps its meaning (advice), and so do the changed-files check, the Git guard and the workspace scan.
  They run after the call and also see what an accepted command did in the workspace. What it did outside the workspace
  is not observed, and the question says so.

**What the person is shown:** the engine's sentence as the prompt, and as context the command or the paths, the
directory relative to the workspace, and the reason, labelled as the agent's own words. Everything goes through the
run's redaction and the escaping of the terminal prompt. If redaction masks a part, the mask is shown.

**How the answer returns.** `agent.AgentExecutionInput` stays data. An optional interface, `ApprovalAdapter`, takes a
function that asks and returns the decision; the executor finds it like the progress interfaces. The runtime, not
the adapter, checks the policy, writes the events and calls the `DecisionProvider`. The adapter only translates.

- One question per node run is open at a time; further requests wait in order. An attempt has at most 20
  questions; the rest are declined.
- `approved` sends `accept`. `rejected` sends `decline`: the turn goes on, and the node does not fail because of it.
  This differs from a human node, whose rejection is the result of the node.
- If Codex withdraws the question (`serverRequest/resolved`, or the turn ends), waiting stops and the decision is
  recorded as `withdrawn`.

**Events.** The two events of ADR-0017 stay; there is no new type. All additions of this ADR (also `adapter_mode`) come in one
new event schema, the next free number. The two events get `approval_id`
(made by the engine), `source: agent` and the attempt ID, and `approval_decided` may say `withdrawn`. For a human node
nothing changes. A declined request that nobody was asked about is a `status` with the new code `request_declined`.
`blast_radius` on an Agent's question is the level of the asking node itself. It is always L3: this mode needs a key in
`environment_refs`, and ADR-0078 rates such an Agent L3 (`environment_ref`). The level is recorded in
`approval_requested` and shown in the terminal prompt and the inbox. *(Changed after review.)*

**API.** `GET /approvals` lists the question with its `approval_id`, and the decision route takes that ID. A decision
for an Agent without the ID, or with the ID of an earlier question, is refused, so a late click cannot answer the next
question. First decision wins, per question.

**Time.** A question has no timeout of its own, as in ADR-0017. It counts against `timeout_seconds` of the node and
the run limit; when one passes, the attempt ends as a timeout and nothing was approved. The node keeps its slot.
Without either limit a question under `serve` could wait for ever when nobody watches. So this mode requires one: the
node's `timeout_seconds`, the graph's `limits.run_timeout_seconds`, or `--run-timeout` of `run` (`serve` has no such flag).
Without one the run is refused in preflight, and the message names the node and the settings. *(Changed after review.)*

**Nobody can answer any more:**

| Case | Result |
| --- | --- |
| the terminal closes, the provider fails | no `accept` is sent; the node stops as a cancelled or failed node does today |
| cancel or timeout while waiting | the tree is terminated; no decision, unless one was already taken (ADR-0017) |
| the runner dies while waiting | the server's input closes and it should end; if not, `runs orphans` finds it |
| resume after that | the Agent node is **uncertain**, not waiting: its process is gone, so the question cannot be continued. `--retry` starts a new attempt, which asks again. An earlier decision is never used again |

A recorded `approved` means that the person agreed. If the runner died right after it, the log does not say whether
the command ran.

### 8. Cancel

Cancel is the end of the context, as in ADR-0034. The process tree is terminated by ADR-0028; `turn/interrupt` is not
sent. It would be a request that Codex may answer late, while the tree decides in any case. Usage that was reported
before the cancel is kept. Remote work ends when the connection of the process ends, which Tarmind cannot check.

### 9. Redaction

Protocol lines, stderr, vendor errors and the login message are never logged or stored. New text in events is only
what the person is shown in a question. That is a change: ADR-0011 keeps command text out of the log. It is allowed
for a question only, because a decision without its subject cannot be reviewed later.

### 10. What the permissions report says

The report names only what was shown to hold. This mode starts with the same answers as `exec`.

| Permission | State in this mode |
| --- | --- |
| `network: off` | `unenforceable`, until spike 15a (#727) has shown the setting to work in this mode too and T10 (#728) is built. The protocol has an explicit field for it, so the pin needs no new flag |
| `paths.write` | as today: `detected`, and `contained` with `isolation: worktree` |
| `shell`, `commands` | `unenforceable`, as today. An approval is a person's answer, not an enforcement |

`GET /capabilities` shows the mode, the supported protocol versions and `usage_reporting: true`. A decision made by the
policy instead of a person belongs to F3.9 and is not part of this ADR (D2 = A).

### 11. Platforms

Linux and macOS. On Windows the mode fails closed with `codex_unsupported_platform`, as `exec` does, until the
real Codex smoke of F3.4a (W8) has removed that guard. Stdio needs nothing more there.

## What cannot be known without the real CLI

1. Whether the private `CODEX_HOME`, the `untrusted` setting and the login by message work together, and whether a
   usage-based key is enough for every model.
2. Whether `thread/start` answers with exactly the values that were asked for (decision 3.5).
3. How often Codex asks with `on-request`, and whether a declined request leads to a useful turn or to repeated ones.
4. What an accepted command can reach, and what environment it gets.
5. Whether the sandbox denies network and outside writes in this mode (#727, for `exec` as well).
6. Whether the server ends within 5 s after its input closes, also with an open question.
7. The longest real line, and whether 1 MiB is enough.
8. Whether instructions or skills are read from `HOME` when `CODEX_HOME` is private.
9. How often the excerpt changes between releases, that is, what the version list costs.

## Alternatives considered

### Stay with `exec` only

Pros: nothing new to maintain; works with a saved ChatGPT login.
Cons: no approvals; the owner chose the second mode (D1 = A). Usage alone does not need this mode: `exec` may report it
too (#756).

### App-server replaces `exec`

Pros: one code path.
Cons: rejected by D1. It would drop the saved login and tie every user to a listed version.

### One server for a run, or the shared daemon

Pros: faster start; one login.
Cons: see decision 2; the daemon also outlives the run and belongs to the user.

### The user's own `CODEX_HOME`

Pros: the saved login works.
Cons: user configuration, rules, MCP servers and hooks apply, and `thread/start` writes to the user's configuration
file. Reading the merged configuration first and refusing what is not known would need a list that follows every
release.

### Accept every version, or a range

Pros: no work at each release.
Cons: the protocol has no version of its own, and a changed meaning of an approval field would not be noticed.
A middle way is to run the schema generator in `Detect` and compare the excerpt; it is question 3.

### Types written by hand, or a generator from another ecosystem

Pros: less code of our own, or none.
Cons: hand-written types have no check against the source. Generators for Go types from JSON Schema add a dependency
or Node.

### A new event type for Agent questions

Pros: ADR-0017 stays untouched.
Cons: the inbox, the export and every reader would learn a second kind of waiting. #224 D3 = A chose the existing
events for the same need.

### Tokens as they arrive (`item/agentMessage/delta`)

Pros: live text.
Cons: a secret can be split over two deltas, and redaction works on whole records. Left out of the first version.

## Consequences

### Positive

- A person can let one command pass instead of losing the attempt, and the log shows the question and the answer.
- Token usage per attempt, once ADR-0107 is accepted.
- The end of a turn is explicit; a cut stream always fails.

### Negative / trade-offs

- A new Codex release does not work in this mode until its version is added.
- An API key is needed.
- An accepted command is not confined by Codex, and Tarmind sees only its effect in the workspace.
- A graph without a time limit does not run in this mode until one is set.
- A waiting Agent holds a slot, its process and its round. A person who is away can cost the attempt its time limit.
- Two modes have to be kept working.
- Command text of a question enters the run log.

## Compatibility and migration

- Without the flag nothing changes: same arguments, events and tests.
- Graphs and their hashes do not change. Old logs read unchanged. A Tarmind that does not know the new event schema
  refuses a log that uses it (ADR-0027). The number is taken when the work starts: 29 is claimed by ADR-0107.
- `resume` accepts approval events on an Agent node from the new schema on; before it, they stay an inconsistent log.
- The loop, Gates and tiers see the same adapter contract. ADR-0106 (proposed) does not change this one: an
  attempt that waits has not ended.

## Acceptance criteria

All use a fake app-server: a small Go program built by the test, which reads and writes protocol lines. None needs
Codex, a network or a key.

| # | Criterion | Test |
| --- | --- | --- |
| 1 | The shared conformance suite passes in this mode; a stream without `turn/completed` fails | `TestAppServerConformance` |
| 2 | Without `--codex-mode` the arguments and events of `exec` do not change, and the F1.2 tests pass unedited | `TestCodexModeDefaultsToExec`, existing F1.2 tests |
| 3 | An unlisted version is refused before a server starts, with both remedies, and `exec` is not started | `TestAppServerRefusesUnlistedVersion` |
| 4 | Each single difference in the answer to `thread/start` fails the call; the fake sees no `turn/start` | `TestAppServerRefusesDifferentEffectiveSettings` (one case per value) |
| 5 | The server gets a private `CODEX_HOME`, no login key in its environment or arguments, and the workspace as `untrusted`; the directory is gone afterwards, also after an error | `TestAppServerPrivateHomeAndLogin` |
| 6 | Generated types equal the committed ones; a changed excerpt fails the check | `TestProtocolTypesAreGenerated`, `TestExcerptIsClosedUnderReferences` |
| 7 | Mapping of decision 6: every row, unknown items skipped, no reasoning, command text or output in any event | `TestAppServerProgressMapping` |
| 8 | A path only reported by Codex is not a changed file; a real edit is | `TestAppServerChangedFilesComeFromGit` |
| 9 | Usage is the last total; it survives a failed turn; without a report it is absent, not 0 | `TestAppServerUsage` |
| 10 | A request gives `approval_requested`; the decision reaches the fake as `accept` or `decline`; two requests in one attempt have two IDs | `TestAppServerApprovalRoundTrip` |
| 11 | No answer other than `accept`, `decline` or an empty grant for the turn is ever written, for every request of the table | `TestAppServerNeverSendsBroadApproval` |
| 12 | A node that restricts `network` or `paths.write`, a command that is too long or missing, and a path outside the workspace are declined without a question | `TestAgentApprovalDeclinedWithoutAsking` |
| 13 | Without a terminal the policy is `never`; a request that comes anyway is declined | `TestAppServerWithoutPersonNeverAsks` |
| 14 | Cancel, timeout, a failing provider and a closed terminal while waiting: no `accept` is written, and the process tree is gone | `TestAppServerWaitEndsWithoutApproval` |
| 15 | A log cut while an Agent waits: the node is uncertain; `--approve` for it is refused; a retry asks again | `TestResumeAgentQuestionIsUncertain` |
| 16 | A decision without an ID, or with an old one, is refused; the open question stays open | `TestDecideAgentQuestionNeedsItsID` |
| 17 | A secret in a command, a path, a reason or a vendor error is in no event, error or output | `TestAppServerRedaction` |
| 18 | The permissions report is the same for both modes | `TestPermissionsReportCodexModes` |
| 19 | A real run with an edit, a question approved and one rejected, usage and a cancel is recorded | `docs/validation/F1.2-codex-app-server-smoke.md` |
| 20 | A command request of a node with `isolation: worktree` and no policy is declined without a question | `TestAgentApprovalDeclinedForIsolatedNode` |
| 21 | An Agent's question is recorded and shown with level L3 | `TestAgentApprovalRecordsLevelL3` |
| 22 | A Codex node with neither a node nor a run time limit is refused before the run starts; each limit alone is enough | `TestAppServerRequiresATimeLimit` |

## Plan

Each step is one pull request. The mode stays out of the help text until S5.

| Step | Content | Real Codex? |
| --- | --- | --- |
| S0 | Spec for the mode in `docs/features/`, with these criteria; registry entries | no |
| S1 | Generator, excerpt and Go types; check in `make check` (6) | **once**, to write the excerpt; the schema files in the vendor's repository at the pinned tag can serve until then |
| S2 | Protocol client over pipes and the fake server: framing, IDs, handshake (3, 4) | no |
| S3 | Private home, login, one turn, answer, Git evidence, progress, conformance (1, 5, 7, 8) with policy `never` | no |
| S4 | Event schema with all additions; flag, `adapter_mode`, capabilities, report (2, 13, 18, 22) | no |
| S5 | **Smoke without approvals:** unknowns 1, 2, 5 to 8 | **yes**, with a key; started by the owner |
| S6 | `ApprovalAdapter`, runtime, terminal prompt, resume (10 to 12, 14, 15, 17, 20, 21) | no |
| S7 | API and desktop inbox: question ID, wording, Settings (16) | no |
| S8 | **Smoke with approvals** (19), unknowns 3 and 4 | **yes** |
| S9 | Usage (9), after ADR-0107 and #756 | no |

If S5 shows that decision 5 does not work, S6 to S8 wait for a new decision. S1 to S4 have value alone only if the smoke
follows, so a date for S5 should be known before S1 starts.

## Questions for the owner

D1 and D2 are answered. Open:

1. **Login.** Is an API key as the only login acceptable for this mode? Recommended: yes. Otherwise the mode needs the
   user's `CODEX_HOME` and with it the user's configuration.
2. **Accepted commands.** May a person let one command run outside the Codex sandbox, as described in decision 7?
   Recommended: yes, one command at a time and never for a node that restricts network or writes, or that is isolated.
   The stricter choice asks nothing about commands, which leaves almost nothing to approve.
3. **Versions.** An exact list, or also a version whose generated excerpt is identical? Recommended: the list first; the
   comparison after S5 has shown what it costs.
4. **Command text in the log.** May a question store the command it is about? This would be an exception to a decision
   you already made: #222 D2 = A keeps raw vendor payload, tool content included, out of the trace (ADR-0011).
   Recommended: yes, only for a question a person is asked, redacted and bounded. Without it the log cannot show what
   was approved. If not, the log stores that a command was asked about and the answer, and only the prompt shows it.
5. **Rejection.** Should a rejected command let the turn go on, or fail the node as a human node does? Recommended:
   go on.
6. **Smoke tests.** Who runs S5 and S8, with which key, and when?
7. **Changes made after review.** Do you accept these three? (a) A question shows and records level L3. (b) Command
   questions of isolated nodes are declined in this version, so such a node gains little from approvals. (c) This mode
   requires a node or run time limit. Recommended: yes to all.

## Validation

This ADR changes documents only. The decision works in practice when criteria 1 to 18 and 20 to 22 pass in CI and
criterion 19 is recorded with the Codex version, the commands and the observed answers to the nine unknowns. If S5 needs
a version other than 0.180.0, the excerpt is made again first.
