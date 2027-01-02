# A2A client spike - a remote agent as a node

**Status:** desk study, done 2026-12-31. No code, no dependency, no call to an agent service.
**Issue:** #228. The owner ticked D1 = A: the client only. The server waits for the decision on the local/cloud
boundary.
**Answer:** **not now**, accepted (owner, 2027-01-01, #228), with the three conditions under "What would change the
answer". See "What the owner decided".

## Question

Can an Agent node hand its task to a remote agent over the Agent2Agent protocol (A2A), and keep what Tarmind promises:
evidence before acceptance, bounded retry, a complete trace, resume, and nothing sent without consent?

## The protocol today

| Fact | Source (all read 2026-12-31) |
| --- | --- |
| The current version is **1.0**. 1.0.0 is from 2026-03-12, the patch 1.0.1 from 2026-05-28. Only `Major.Minor` counts for compatibility | [releases](https://github.com/a2aproject/A2A/releases), [specification](https://a2a-protocol.org/latest/specification/) 3.6 |
| 1.0 broke 0.3 on the wire: method names (`message/send` became `SendMessage`), no `kind` member, other enum spelling. A server reads a request without `A2A-Version` as 0.3 | [changelog](https://github.com/a2aproject/A2A/blob/main/CHANGELOG.md), specification 3.6.2 and Appendix A |
| 1.1 is planned: task timeline, event filtering, streaming in both directions, human-in-the-loop patterns, and a CLI for coding tools | [roadmap](https://github.com/a2aproject/A2A/blob/main/docs/roadmap.md), updated 2026-09-15 |
| The project is under the Linux Foundation, Apache 2.0, with official SDKs for Python, Go, JavaScript, Java, .NET and Rust | [repository](https://github.com/a2aproject/A2A) |
| The Go SDK is v2.9.0 (2026-11-17), promises source compatibility within v2, and brings gRPC, protobuf and OpenTelemetry modules | [stability](https://github.com/a2aproject/a2a-go/blob/main/STABILITY.md), [go.mod](https://github.com/a2aproject/a2a-go/blob/main/go.mod) |

**Stability:** the 1.0 text has been stable for nine months. The installed base is not all there yet (next table), and
no document found promises how long 0.3 stays supported.

### Who implements it

| Product | What it has | Protocol | Use as a node |
| --- | --- | --- | --- |
| Gemini CLI, [A2A server](https://github.com/google-gemini/gemini-cli/tree/main/packages/a2a-server) | a coding agent behind A2A. "All code in this package is experimental and under active development." It takes a `workspacePath` in message metadata and accepts loopback `Host` headers only | pins JavaScript SDK 0.3.11 | local, so the installed `gemini` adapter already covers it |
| Gemini CLI, [remote agents](https://github.com/google-gemini/gemini-cli/blob/main/docs/core/remote-agents.md) | a client | same SDK; the examples say 0.3.0 | none: it calls agents |
| [Amazon Bedrock AgentCore](https://docs.aws.amazon.com/bedrock-agentcore/latest/devguide/runtime-a2a-protocol-contract.html) | hosting for an agent the customer writes | the examples use `message/send` and `protocolVersion` 0.3.0 | only an agent someone built |
| [Microsoft Agent Framework](https://devblogs.microsoft.com/agent-framework/?p=5367) (.NET, post of 2026-04-28) | client and hosting packages, "still in preview" at that date | 1.0 | only an agent someone built |
| Codex | an open [feature request](https://github.com/openai/codex/issues/58146) for a client | - | none |
| Claude Code, Cursor, GitHub Copilot, OpenCode, Devin, Jules | two web searches found no official page about A2A. That is no proof of absence | - | none found |

Community wrappers put coding CLIs behind A2A. They were not assessed: Tarmind starts those CLIs itself.

**The result that decides most:** no hosted coding agent with a documented A2A 1.0 interface was found. The one coding
agent with an A2A server is experimental, speaks 0.3 and is local.

## How it maps to our contract

A2A client calls fit `Execute` (ADR-0034) without a new method: send the message, follow the task, return the result.

| A2A | Tarmind | Fit |
| --- | --- | --- |
| Agent Card | `Detect` | partly. Detection must not contact anybody: `GET /capabilities` would report "configured", and the card is read in preflight, after consent |
| Message with parts | the node's task, plus files the graph names | good |
| Task ID | nothing | **gap.** The server makes it and Tarmind has no place for it |
| Context ID | nothing | not used. A conversation kept by the agent would be state outside our trace |
| Artifact, `text` part | `summary` | good, bounded |
| Artifact, `data` part | `raw_metadata` | good, as untrusted JSON |
| Artifact, `raw` or `url` part | nothing | **gap.** `ArtifactReference` is a name and a reference, without content. `raw` would need the store (ADR-0074); a `url` is never fetched |
| A direct Message instead of a Task | `summary` | possible. There is no ID, so it cannot be cancelled or found again |
| Streaming | `ExecuteWithNormalizedProgress` | partly, see below |

### States

| Task state | Outcome of the call |
| --- | --- |
| `SUBMITTED`, `WORKING` | running |
| `COMPLETED` | the call returned. It is **not** green: the Gate decides |
| `FAILED`, `REJECTED` | operational error with a fixed code, no output |
| `CANCELED` | cancelled if we asked for it, else an operational error |
| `INPUT_REQUIRED` | error `input_required`, after a cancel request. `Execute` has no way to ask a person; a Human node before the Agent node is the way today |
| `AUTH_REQUIRED` | error `auth_required`, after a cancel request. No credential is ever sent in a message |
| unknown or `UNSPECIFIED` | error, never success |

### Progress and events

- A state change becomes `status` with a code from our closed list. Text of a status message can become `text_delta`,
  within the bounds and redaction of ADR-0011.
- `data` parts and metadata are dropped from progress. The Gemini CLI extension, for example, sends the agent's thoughts
  and tool calls there, and ADR-0011 excludes both reasoning and tool content.
- `command_*`, `tool_call_*` and `file_changed` stay empty. 1.0 has no standard form for them.
- The stream is not the result. The specification says that a client that reconnects may miss status messages, and that
  messages are no "reliable delivery mechanism for critical information" (3.7). The result is read from the final Task.
- A new fact is needed: which remote task belongs to which attempt, and how it was last seen. That is a new event or a
  private file, and an ADR.

### Correction loop

A finished task takes no more messages, so each attempt is a new task with the full feedback. Attempts and their bound
stay ours. Any retry inside the remote agent is invisible.

## Cancel, timeouts, lost connections, crash

| Case | What A2A gives | What Tarmind would do |
| --- | --- | --- |
| Cancel, node or run timeout | `CancelTask`; "success is not guaranteed" (3.1.5) | send it once with its own short limit, then end the node as today. The trace says `confirmed` or `not confirmed`. `process_terminated` and `executor_abandoned` describe local work and must not be used for this |
| Connection lost, task ID known | `SubscribeToTask` starts with the current Task; `GetTask` works too | reconnect within the node's time, bounded. Read the final Task, never glue pieces of an artifact together |
| Connection lost before the task ID arrived | the server **may** detect a repeated `messageId` (3.3.1) | never send again by itself. The node fails, and says that a remote task may be running. Only the person can ask for a retry, after a clear warning that it may start a second remote job |
| Agent waits a long time | push notifications to a web address | not possible: Tarmind listens on loopback only. Follow the stream or poll |
| Tarmind crashes | the task goes on; a server may delete finished tasks | the node is `uncertain` (ADR-0070), as today. `--retry` starts a **second** task while the first may still run and cost money. The owner accepts that only when the person asks for it, with a clear warning |
| Resume that attaches to the old task | `GetTask` with the ID | needs the ID made durable before the wait, a new class beside `kept`, `pending`, `uncertain` and `waiting`, and an amendment of ADR-0070 |

Two details of our own code matter here:

- ADR-0083 finds leftover processes on this machine. It cannot find a remote task. A similar private record is the
  model.
- ADR-0106 (accepted 2027-01-01, implemented with #712, [#782](https://github.com/Neuvelia/agent-plane/pull/782)) records a result when the node ends. Remote tasks are long, so without it a crash beside a
  slower node would lose a finished remote answer.

## Evidence

Our file evidence is what Git sees in a workspace on this machine (ADR-0010). A remote agent does not write there.
What it says about changed files is a claim.

| Mode | How a change arrives | Evidence |
| --- | --- | --- |
| **1. Answer only** | text or JSON, no file change | a Gate checks the output: schema, exact comparison. Enough for a review or a plan, not for code |
| **2. Edits as data** | the agent returns edits in the grammar of ADR-0066, and Tarmind applies them inside `allowed_paths`, in an isolated worktree | full: Git evidence, scope check, `test_command` Gate, integration. It is the only mode that keeps the promise for code |
| **3. Branch or pull request** | the agent pushes to a Git host | Tarmind would have to fetch and judge a branch. That is #227, not this |
| **4. Same machine** | an A2A server on loopback writes into the workspace | Git evidence works, but Tarmind does not own the process. The installed adapters do this better |

Mode 2 needs an agent that follows our edit grammar. A2A has no standard for it. A model endpoint does the same without
A2A (F1.6b), so A2A adds something only when the remote agent has tools or knowledge that a model has not.

## What would be sent, and consent

- Sent: the task text, the content of files the node lists (`allowed_paths`, `context_refs`), and the feedback of a
  failed check. Not sent: the repository, its history, its address, other files, environment values or local paths.
- The secret scan of F1.6b runs over all of it before each request. A hit stops the call.
- Consent has two answers in the project. ADR-0066 (accepted) puts it on each node: `data_egress: remote`. For cloud
  agents the owner ticked D2 = A on #227: in the policy, visible before the run. The owner decided (2027-01-01) that all
  remote agents get **one** consent rule, and that it is decided together with #227. In either case the host is shown before
  the run.
- A remote agent can act outside this machine, and Tarmind sees none of it. The proposed level is always L3 (ADR-0078).
- How long the agent keeps the content is the provider's rule. A2A gives no promise.

## Authentication and secrets

- The address, protocol version and key come from the runner's configuration, as in ADR-0066 decision 4. The graph has
  only a name. The key is a secret reference (F3.8).
- `secret_env` on the node (ADR-0101) does not fit: it delivers a variable to the process of a CLI, and there is none.
- The Agent Card is untrusted input. It may say what it needs, but it never chooses the host, the header or the key. An
  interface on another origin than the configured one is refused.
- First version: a bearer token or an API key in a header, HTTPS except on loopback, no redirect, no proxy. Not: keys in
  a query or cookie, OAuth flows, OpenID Connect, client certificates. Hosted platforms often need one of these.
- A signed card proves who wrote the card, not that the agent is good.

## What comes back is untrusted

- Sizes, counts and nesting are bounded before parsing. Unknown members are ignored; a wrong type is an error.
- A `url` part is never opened. A `filename` is never used as a path. No text is executed.
- Text can hold instructions for the next agent. It gets the same treatment as every agent output: a value on an edge,
  visible in the trace, checked by a Gate. It gives no permission.
- Redaction applies, and an output that holds a known secret is not accepted.
- Error text of the provider is not shown; a fixed code is.

## Usage and cost

The protocol has no field for tokens or cost (checked in
[a2a.proto](https://github.com/a2aproject/A2A/blob/main/specification/a2a.proto)). An agent can put numbers into metadata
in its own form. So usage is `nil`, shown as unknown, and no `usage_recorded` event (ADR-0107, proposed, [#794](https://github.com/Neuvelia/agent-plane/pull/794)) is written. A
task that nobody cancelled in time costs money that Tarmind cannot show.

## Is #222 ready for this?

Enough for this study; not for an adapter. PR #787 added one suite for the installed CLIs. Its cases (unknown usage,
unknown fields, vendor error, cut stream, cancel) are the right ones, but its fixtures are shell scripts of a fake CLI.
An A2A client needs the same cases against a fake HTTP server. Capabilities v1 and event normalization of #222 are open.

## Server side

Not studied, by the owner's choice. One fact for that decision: an A2A server takes work from outside, so it changes who
may start a run on this machine, and callers that are not local cannot reach a loopback listener.

## Recommendation

**No, not now.** The protocol is good enough. The reason is the missing other side: no remote coding agent
to connect to was found, and the one local server speaks the old version. The mode that is worth something for code (2)
needs parts that are not finished: the wired HTTP client, consent and edit application of F1.6b. Building now means a client tested
only against our own fake.

**Place in the roadmap** (owner, 2027-01-01): no feature of its own. A2A and cloud agents (#227) share one registry entry or
note. The registry has no entry for #227 today, so this document holds the conditions until that one is made.

- It would depend on F1.6b (client, consent, edits), F3.3, F3.10a and F1.8.
- It would need ADRs for the adapter and its trust boundary, for the remote task record, and an amendment of ADR-0070 if a
  resume attaches.

### What would change the answer

To **yes**, when all three hold:

1. A person names one real agent they want as a node, with a documented A2A 1.0 interface and a login by bearer token or
   API key.
2. F1.6b is wired: the endpoint configuration, `data_egress`, the secret scan and the edit application work in a run.
3. Mode 1 or mode 2 is enough for that agent.

To **never**, when hosted coding agents settle on their own APIs with pull requests (then #227 is the way), or when ACP
(#224) covers the agents people use.

Look again when A2A 1.1 is released, when a vendor of a supported CLI ships a 1.0 server, or at the start of Phase 4.

### The smallest first step, once the conditions hold

A read-only client in mode 1, `internal/agent/a2a`, not wired to any command. Loopback addresses only, protocol 1.0
only, JSON-RPC and server-sent events with the standard library, no SDK. The Go SDK stays out of the engine: its module brings
gRPC, protobuf and OpenTelemetry for four calls (send, get, subscribe, cancel).

All tests use a fake server on loopback:

| # | Criterion | Test |
| --- | --- | --- |
| 1 | A completed task gives the exact text; each other final or interrupted state gives its fixed code and no output | `TestTaskStatesMapToOutcomes` |
| 2 | After a cut stream the client reconnects at most 3 times and returns the text of the final Task; the send request was made once | `TestLostStreamReadsTheFinalTask` |
| 3 | A connection cut before the task ID arrives gives one send request and the code `remote_task_unknown` | `TestSendIsNeverRepeated` |
| 4 | Cancelling `ctx` makes one cancel request and returns within 5 s of a fake clock, also when the server never answers | `TestCancelIsBounded` |
| 5 | A non-loopback address, another origin in the card, a redirect and protocol 0.3 are refused; the second server counts 0 requests | `TestOnlyTheConfiguredOriginIsContacted` |
| 6 | A body over 1 MiB, a `url` part, a wrong type and a deep JSON value are refused; no file is written and no address opened | `TestUntrustedReplyIsBounded`, `FuzzParseTask` |
| 7 | Usage is `nil`; the key and the provider's error text are in no error, event or log | `TestUsageIsUnknown`, `TestKeyAppearsNowhere` |

Then, each with its own decision: the remote task record and events, the wiring with consent, mode 2, attaching at
resume.

## What the owner decided

Accepted (owner, 2027-01-01, #228):

1. **Not now.** A2A is taken up when the three conditions above hold.
2. **One consent rule** for all remote agents. Whether it lives on the node (ADR-0066) or in the policy is decided together
   with #227.
3. **One shared registry entry or note** with the cloud agents of #227, no entry of its own.
4. **After a lost connection** a retry may start a second remote job only when the person asks for it, with a clear warning.
   So the correction loop never does it by itself.

## Limits of this study

- Only documents and public repositories were read. No server was started and no agent was called.
- Pages were read partly through a summarising tool. The specification text, `go.mod`, the package files and the release
  dates were read directly from the repositories on GitHub.
- "Not found" means two web searches, not a check with each vendor.
- ADR-0107 ([#794](https://github.com/Neuvelia/agent-plane/pull/794)) is proposed; its text can still change. ADR-0106 ([#782](https://github.com/Neuvelia/agent-plane/pull/782)) is accepted and implemented (#712).
