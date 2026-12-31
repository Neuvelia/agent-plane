# ADR-0056 - GitHub Copilot CLI adapter: process permissions and evidence

**Status:** accepted, pending spike (2026-11-30). The owner accepted the recommended option A for decisions D1-D4 on issue
#265 on 2026-11-30. The protocol assumptions below and the JSONL record shapes are **assumed** from
the issue plan, the public description of the CLI and the Copilot SDK session events and have **not** been exercised
against a running CLI. They are confirmed or changed by the spike in `docs/validation/F1.2f-copilot-cli-spike.md`
(static part run 2026-12-29 without a session; live spike NOT RUN); every change lands here as an amendment.
**Date:** 2026-11-30

> Later: [ADR-0101](0101-secret-references-on-agent-nodes.md) (accepted 2026-12-31) also lets `secret_env` carry this login key.

## Context

ADR-0009 and ADR-0034 fix a provider-neutral Agent adapter interface. ADR-0010 fixes the process, permission and
evidence invariants for Codex; ADR-0051 maps them to Claude Code and, in section 4, makes the Git control-file guard an
invariant of every adapter whose agent can write files; ADR-0053 and ADR-0054 map them to the Cursor and Gemini CLIs.
F1.2f adds the installed GitHub Copilot CLI (`copilot`), reusing the pieces extracted by #261: the private directory in
`internal/agent/cliproc`, the shared guard in `internal/gitstate` handed over through the adapter's `Workspaces` port,
and the one-row adapter table.

Copilot differs from the other adapters in ways that shape this ADR. Its permission boundary is argv: session-only
`--allow-tool`/`--deny-tool` rules, where a deny rule wins over an allow rule. It ships a built-in GitHub MCP server that
can act on GitHub with the user's token (push, comment, open pull requests), so the token in the environment is a GitHub
credential, not only a model key. It reads custom agent profiles (`.github/agents`) and instruction files from the
workspace. There is no schema flag.

## Decision

### D1-D4 (accepted by the owner on #265, 2026-11-30)

| ID | Decision (option A of issue #265) |
| --- | --- |
| D1 | A native adapter `copilot` in `internal/agent/copilot`, not the generic ACP adapter (#224): deny rules and the built-in GitHub MCP server need adapter-specific checks. Adapter ID `copilot` (also the capability row), error-code prefix `copilot_`. |
| D2 | Authentication through a fine-grained personal access token with only the "Copilot Requests" permission, in `COPILOT_GITHUB_TOKEN` (or `GH_TOKEN`) named in the node's `environment_refs`; `run` refuses to start while that variable is set unless `--redact-env` names it (ADR-0058). The `gh` or keychain login (which needs the real `HOME`) is out of v1. |
| D3 | The built-in GitHub MCP server is disabled (`--disable-builtin-mcps`, plus `--deny-tool github-mcp-server`). `Detect` fails closed (`copilot_unsupported_capability`, with its own message) when `--help` does not list the switch. |
| D4 | The shell tool is denied in v1 (`--deny-tool shell`): file tools only, as ADR-0051 D4. Builds and tests stay in Shell or Gate nodes. |

The result rule (no schema flag, so the final assistant message must be exactly one JSON object `{summary, artifacts}`,
else `copilot_result`) follows ADR-0054 D5 and is not an owner decision of #265.

### Invocation (assumed protocol)

```text
copilot -p -                          # prompt on stdin (`-` is an adapter constant, never task text)
  --output-format json                # JSONL, one object per line
  --allow-tool write                  # file edits
  --deny-tool shell                   # deny wins over any allow rule
  --deny-tool github-mcp-server       # belt and braces for D3
  --disable-builtin-mcps              # D3
  --disallow-temp-dir                 # the file tools cannot reach the private HOME under the temp directory
  --no-auto-update
```

No `--model`: the CLI default is used. `cmd.Dir` is the validated workspace. The task, advisory `allowed_paths`,
`context_refs` and correction feedback go on stdin as untrusted data, never in argv. The environment is exactly the named
`environment_refs` values plus a private `HOME`, `XDG_CONFIG_HOME` (`<HOME>/.config`) and `XDG_STATE_HOME`
(`<HOME>/.local/state`). `environment_refs` may not name those, `COPILOT_HOME` or `COPILOT_ALLOW_ALL` (assumed to be the
environment form of `--allow-all-tools`). Command-line allow/deny rules are assumed to be session-only and never written
to the configuration; the private `HOME` starts empty, so no user MCP configuration or permission file is read.

**Assumptions to confirm (spike):** every flag and value; that `-p -` reads stdin (otherwise a prompt file in the
private `HOME`, never argv); that `write` covers the edit tools and `shell` every command; that deny wins; that
`--disallow-temp-dir` does not also block a workspace under the temp directory; where config, state and logs go under a
private `HOME`; whether the CLI asks for folder trust headless; telemetry and its switch (the static part found a
documented one, which the adapter does not set: undecided).

### Copilot CLI-to-Codex invariant mapping

| Codex invariant (ADR-0010) | Copilot CLI |
| --- | --- |
| `--ask-for-approval never` | non-interactive `-p` with explicit `--allow-tool write`; everything else is not approved; never `--allow-all-tools`, `--allow-all`, `--yolo` |
| `--sandbox workspace-write` | no adapter-controlled OS sandbox; `--deny-tool shell`, built-in MCP off, never `--allow-all-paths` or `--add-dir`, `--disallow-temp-dir`; the tool-kind allowlist in the stream check; v1 agents have file tools only |
| `--ignore-user-config` | a private `HOME` and XDG directories; a workspace holding `.github/agents`, `.claude/agents` (amendment 2026-12-29), `.github/hooks`, `.copilot`, `.mcp.json` or `.vscode/mcp.json`, or an ancestor holding one of these (except `.copilot` in the real home directory), is rejected (`copilot_workspace_config`) |
| `--ephemeral` | the private `HOME` is removed after the run, so no session state, log or credential cache survives |
| `--output-schema` + `--output-last-message` | no schema flag: the result is the last `assistant.message`, exactly one JSON object `{summary, artifacts}`, validated strictly |
| `--json` | `--output-format json` |
| `--no-daemon` | not applicable; `--no-auto-update` |
| never widen the sandbox | never `--allow-all-tools`, `--allow-all-paths`, `--allow-all`, `--yolo`, `--allow-tool 'shell...'`, `--allow-all-urls`, `--allow-url`, an MCP enable flag (`--additional-mcp-config`, `--enable-all-github-mcp-tools`, `--add-github-mcp-tool`, `--add-github-mcp-toolset`), `--agent`, `--resume`; a test pins the whole argv |

Detection: an absolute executable `Binary`, the first line of `--version` (a dotted version token, assumed; the real
1.0.129 prints another form and is refused, amendment 2026-12-29) and `--help`
probes for `--prompt`, `--output-format`, `--allow-tool`, `--deny-tool`, `--disable-builtin-mcps`, `--disallow-temp-dir`
and `--no-auto-update`, 10 seconds each, in a fresh private `HOME` with no `environment_refs`, Darwin and Linux only. No
minimum version is enforced until the spike sets one. The npm install (`#!/usr/bin/env node`) cannot pass `Detect`:
probes run without `PATH`.

### Result, progress and evidence

- Assumed record shapes (Copilot SDK session events, `{"type":..,"data":{..}}`): `session.start`, `user.message`,
  `assistant.reasoning`, `assistant.message_delta`, `assistant.message` (`content`, `toolRequests`),
  `tool.execution_start` (`toolCallId`, `toolName`, `arguments`), `tool.execution_complete` (`toolCallId`, `success`,
  `result`, `error.code`), `assistant.usage`, `session.error`, `session.idle` (terminal).
- Required result: the last `assistant.message` after the last tool record, exactly one JSON object with a non-empty
  `summary` and `artifacts` with non-empty `ref`, checked with the shared `UniqueJSON`. `session.idle` is the terminal
  record. A missing, duplicate, oversized, spoiled or invalid message, a `session.error`, or a duplicate terminal fails
  with `copilot_result` and accepts no outputs. Only `assistant.usage` and `session.shutdown` may follow the terminal.
- Exit codes: none besides 0 and a general failure are known, so every nonzero status is `copilot_process_exit`. A
  `session.error` does not cancel the child. No `copilot_policy` code exists until the spike shows a distinct signal for
  Copilot being disabled by an organisation policy.
- Progress projects onto the existing F1.3 types: `session.start` to `status session_started`; assistant text to
  `text_delta`; tool records to `tool_call_started/finished`, `file_changed` (`provenance: reported`, `create`/`edit`,
  path confirmed inside the workspace) or `command_started/finished` (`bash`/`powershell`, no command text);
  `session.idle` to `status turn_completed`. **No new event types and no event schema bump.** Reasoning, deltas, tool
  arguments and results, the task echo, usage, error text, stderr and task text are never projected.
- Tool kinds are an allowlist (`view`, `create`, `edit`, `glob`, `grep`, `report_intent`, `think`, `update_todo`,
  assumed). Any other kind counts as not run only for an explicit rejection (`success: false` and an `error.code` of
  `denied`, `rejected` or `permission_denied`, assumed). Another completion, a denied call still pending at the end of the
  stream, an untrackable denied start or a full table of 1024 pending calls fails the run (`copilot_permissions`, or
  `copilot_result` for the table) and cancels the child where it still runs. A pending call does not mask `copilot_cancelled`.
- A record over 1 MiB is skipped without buffering; only its first 256 bytes are read for a leading `"type"` key. A
  skipped record spoils the candidate final message. A skipped record that may have started a tool call (a
  `tool.execution_start`, or a type that cannot be read, which includes any unparseable record) fails the run with
  `copilot_permissions` at the end of the stream: nothing then proves only allowed tools ran.
- Changed files come from the Git snapshot before and after, never from reported paths. `Usage` and `RawMetadata` are
  `nil`. Cancellation uses `internal/proctree`.
- New diagnostic codes: `copilot_detection`, `copilot_unsupported_platform`, `copilot_unsupported_capability`,
  `copilot_environment`, `copilot_workspace`, `copilot_workspace_config`, `copilot_git`, `copilot_start`,
  `copilot_shutdown`, `copilot_cancelled`, `copilot_process_exit`, `copilot_result`, `copilot_permissions`. All are
  additive values of existing fields.

### Workspace configuration

Custom agent profiles (`.github/agents`) can declare their own tools and MCP servers and the model may delegate to them,
so they are configuration and fail the run (in `.claude/agents` too, amendment 2026-12-29), like `.github/hooks`
(commands around tool calls), `.copilot`, `.mcp.json` and `.vscode/mcp.json` (all assumed). Instruction files
(`.github/copilot-instructions.md`, `.github/instructions/`, `AGENTS.md`) only add text; as rules files for Cursor and
`GEMINI.md` for Gemini they are untrusted context: the prompt says so and nothing is trusted from them.
`--no-custom-instructions` (if it exists) was not chosen, for consistency with the other adapters; the spike can revisit
that. The check runs before the child and after it on every exit path (the Git guard keeps precedence). Because the CLI
may walk up from its working directory, every ancestor of the workspace up to `/` is checked too, for the same paths.

**Home-directory configuration (owner decision A, 2026-11-30).** The CLI always runs with a private `HOME` (and private
XDG directories), so it does not read the real user's home-level configuration through `HOME`. When the ancestor walk
reaches the real user's home directory (supplied by the composition root, `cmd/agentplane`, symlinks resolved), it skips
that CLI's user-level entries there, the entries the CLI reads from `$HOME`: `.copilot` (assumed to hold the user's
settings, MCP configuration and custom agents). Every other entry in the home directory (`.github/agents`,
`.github/hooks`, `.mcp.json`, `.vscode/mcp.json`), every other ancestor, and the workspace root itself, even when it is
the home directory, still fail closed; a `.copilot` in an ancestor that is not the home directory fails too. An unknown
home skips nothing. **Residual risk:** the skip is safe only if the CLI does not reach the real home by another path (its
own ancestor lookup, an absolute path, or a variable other than `HOME`/`XDG_CONFIG_HOME`); the spike must confirm this,
and otherwise a skipped directory could steer the run. The walk compares symlink-resolved paths, so a symlinked workspace
or bound cannot step past its boundary.

### Git control files

ADR-0051 section 4 applies unchanged: the shared guard runs around the child on every outcome and a change is
`copilot_git`, ahead of the run's own failure.

### CLI contract

`agentplane run --adapter copilot --copilot-bin ABSOLUTE_PATH --redact-env COPILOT_GITHUB_TOKEN`, repeatable next to the
other adapters; ADR-0058 makes `--redact-env` mandatory for every set variable in `environment_refs`. `serve
--copilot-bin` is detection only. One row in `cmd/agentplane/adaptertable.go` yields the flags, validation, remedies and
the capability row. `copilot` is not in the PATH-only agent CLI table, so its row is `agent_adapter` whether or not a
binary is configured (`not_configured` without one, as for Codex). No bundled graph template (ADR-0052 rules S3/S7).

## Alternatives considered

- **ACP (`copilot --acp --stdio`, #224) or the generic jsonl-cli profile (#226):** no place for the deny rules, the
  built-in MCP switch, the allowlist or the workspace rule (D1 option B).
- **`gh`/keychain login (D2 option B):** needs the real `HOME`, which would expose the user configuration.
- **Built-in GitHub MCP server read-only (D3 option B):** the token can still act on GitHub if a write tool slips through.
- **Shell allowlist of exact commands (D4 option B):** a later amendment.
- **Disabling instruction files with `--no-custom-instructions`:** stronger, but differs from the other adapters and adds
  an unverified flag to the fail-closed detection.

## Consequences

### Positive

- Same neutral interface, event vocabulary, evidence and cancellation semantics as the other adapters.
- An unknown or future tool kind fails closed instead of being trusted.

### Negative / trade-offs

- v1 agents cannot run commands.
- A repository with custom agent profiles, hooks or MCP configuration (or such a path in a parent directory) cannot be
  used until it is removed.
- The token is a GitHub credential; if a GitHub-capable tool were reachable despite the flags it could act on GitHub.
  The allowlist check detects such a call only after the fact.

### Open risks (trust boundary unknowns, to settle in the spike)

- Whether the file tools can write outside the workspace (absolute paths, `..`, symlinks) without `--allow-all-paths`,
  and whether `--disallow-temp-dir` really keeps them out of the private `HOME`.
- Which workspace, nested or ancestor paths the CLI reads as configuration (`.github/skills`, nested `.github`
  directories below the workspace, `$XDG_CONFIG_HOME` layouts); the ancestor walk is a guess at the lookup.
- Whether organisation policies can re-enable tools or MCP servers regardless of the flags.
- Telemetry: what is sent; a documented switch exists (static part), and whether the adapter sets it is undecided.
- Whether tool records really carry `"type"` first, which the skipped-record rule relies on (otherwise every oversized
  record fails the run closed).

## Compatibility and migration

No graph, event schema or interface change. New CLI flags are opt-in; the other adapters and Shell are unchanged. The
capability report gains an additive `copilot` row (`agent_adapter`).

## Validation

- Deterministic: fake CLI tests mapped in `docs/features/F1.2f-copilot-cli-adapter.md`.
- Spike: `docs/validation/F1.2f-copilot-cli-spike.md` (static part run 2026-12-29; live spike NOT RUN).
- Pending real smoke: AC10 (`docs/validation/F1.2f-copilot-cli-smoke.md`, NOT RUN). Until then F1.2f stays `in_progress`.

## Amendment 2026-12-26: repository settings files

Implemented as recommended; owners may object in review.

A repository does not configure the CLI. The vendor's configuration directory reference
(<https://docs.github.com/en/copilot/reference/copilot-cli-reference/cli-config-dir-reference>) names repository
settings files that the earlier list missed. It now also holds `.github/copilot/settings.json`,
`.github/copilot/settings.local.json`, `.github/mcp.json`, `.claude/settings.json` and
`.claude/settings.local.json`, checked in the workspace and every ancestor, before the child starts and after it ends.
In the real user home the two `.claude` files are skipped with `.copilot` (owner decision A); the others
are still checked there. Still assumed, since no spike or smoke ran: which of these files the CLI reads in print mode,
and that the list is complete.

## Amendment 2026-12-29: agent profiles in `.claude/agents`

Awaiting the owner's confirmation at merge (#265).

The help of copilot 1.0.129, read without a session, says that project agents live in `.github/agents/` **or**
`.claude/agents/`, in the start folder and each parent up to the repository root (up to the home folder outside a
repository), and that an agent file may declare `mcp-servers` and `hooks`. The reason for refusing `.github/agents`
therefore holds for `.claude/agents`. It is added to the list: checked in the workspace and every ancestor, before the
child starts and after it ends, with `copilot_workspace_config`.

**Real user home.** `.claude/agents` is still checked there, unlike the two `.claude` settings files. The help says
`~/.claude/agents/` is never read as a personal directory, so there is no user-level use through `HOME` to skip. By the
same help, inside a repository the lookup stops at the repository root, and the adapter accepts only a Git worktree root
as workspace, so no parent of the workspace, the real home included, is reached. Checking the parents is therefore a
precaution against behaviour the help does not document; nothing was tried in a session. The cost: a person who keeps
Claude Code agents in `~/.claude/agents` cannot use the Copilot adapter on a workspace below their home directory, nor,
wherever the repository is, in a run with `isolation: worktree` under the default worktree root, which is in the user
cache directory, normally below the home directory.

**Version line: `Detect` stays closed.** The real 1.0.129 prints `GitHub Copilot CLI 1.0.129.`, which is not the form
the adapter accepts, so `Detect` fails with `copilot_detection` and no run starts with it. This is kept on purpose.
Accepting that form opens the adapter for the real CLI, and it waits until these points from the static part are
decided, as for Gemini, Grok and OpenCode:

1. whether the skills and commands directories below are refused;
2. whether the adapter sets the documented telemetry switch;
3. whether `COPILOT_ASSISTED_APPROVAL`, `COPILOT_PLUGIN_DIR_ONLY` and `COPILOT_PROVIDER_*` are reserved in
   `environment_refs`;
4. the argv form that passes the prompt on stdin (`-p -` is not documented);
5. the denial codes the adapter expects;
6. where the CLI's cache goes (382 MB is unpacked for each fresh `HOME`).

**Open owner question: the Claude settings files in the real home.** The same help says that `~/.claude/settings.json`
is not read as a personal file either. The walk still skips it, and `.claude/settings.local.json`, in the real home
(owner decision A), while it checks `.claude/agents` there. Whether that skip stays is not decided here; the behaviour
is unchanged.

Not decided here: `.github/skills`, `.agents/skills`, `.claude/skills` and `.claude/commands`, which the CLI also reads.
