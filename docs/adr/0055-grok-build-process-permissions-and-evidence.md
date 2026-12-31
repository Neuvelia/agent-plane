# ADR-0055 - Grok Build adapter: process permissions and evidence

**Status:** accepted (owner, 2026-11-30: the owner accepted D1-D4 = A on issue #264; protocol details pending the
spike). The protocol
details below and the `stream-json` record shapes are **assumed** from the issue plan, which in turn relies on third-party
guides; none has been exercised against a running CLI. They are confirmed or changed by the spike in
`docs/validation/F1.2e-grok-build-spike.md` (NOT RUN); every change lands here as an amendment.
**Date:** 2026-11-30

> Later: [ADR-0101](0101-secret-references-on-agent-nodes.md) (accepted 2026-12-31) also lets `secret_env` carry this login key.

## Context

ADR-0009 and ADR-0034 fix a provider-neutral Agent adapter interface. ADR-0010 fixes the process, permission and evidence
invariants for Codex; ADR-0051 maps them to Claude Code and, in section 4, makes the Git control-file guard an invariant of
every adapter whose agent can write files; ADR-0053 and ADR-0054 map them to the Cursor and Gemini CLIs. F1.2e adds xAI's
installed Grok Build CLI (`grok`, Apache-2.0, `xai-org/grok-build`) as the next adapter, reusing the pieces extracted by
#261: the private directory in `internal/agent/cliproc`, the shared guard in `internal/gitstate` handed over through the
adapter's `Workspaces` port, and the one-row adapter table.

Grok Build's headless flags are reported to be close to Claude Code's (`-p`, `--output-format stream-json`,
`--json-schema`, `--permission-mode`), so most of ADR-0051's mapping is expected to carry over. Two things differ: the CLI
has a `--sandbox` profile option whose default is reported to be `off`, and it may send telemetry and offer remote features
beyond the model call. The CLI is also reported to stop after five minutes of inactivity (1.0.92).

## Decision

### D1-D4 (accepted by the owner, 2026-11-30)

| ID | Decision (option A of issue #264) |
| --- | --- |
| D1 | A native adapter `grok` in `internal/agent/grok`, reusing ADR-0051's mapping; not the ACP adapter (#224, `grok agent stdio`). |
| D2 | File tools only (`Read`, `Edit`, `Write`, `Glob`, `Grep`), `--sandbox workspace` as defence in depth, no shell in v1. Any other tool fails the run (`grok_permissions`). |
| D3 | Authentication through `XAI_API_KEY` named in the node's `environment_refs`. Subscription (SuperGrok / X Premium+) OAuth is out. |
| D4 | Telemetry and remote features are turned off by the adapter (`--no-telemetry`, assumed); `Detect` fails closed (`grok_unsupported_capability`) when the switch is not in `--help`. |

The owner accepted option A for each of them on issue #264 on 2026-11-30. A protocol detail the spike contradicts
is an amendment of this ADR.

### Invocation (assumed protocol)

```text
grok -p                                   # prompt on stdin
  --output-format stream-json
  --json-schema '<schema {summary, artifacts}>'
  --permission-mode dontAsk               # whatever is not pre-approved is denied, never prompted
  --sandbox workspace                     # writes confined to the working directory
  --max-turns 50
  --tools Read,Edit,Write,Glob,Grep       # flag name assumed
  --no-telemetry                          # flag name assumed (D4)
```

No `--model`: the CLI default is used until the spike says otherwise. `cmd.Dir` is the validated workspace. The task,
advisory `allowed_paths`, `context_refs` and correction feedback go on stdin as untrusted data, never in argv. The
environment is exactly the named `environment_refs` values plus a private `HOME`; refs may not name `HOME`, `GROK_HOME`
or `GROK_CONFIG_DIR` (assumed to relocate the CLI's configuration).

**Forbidden in argv** (pinned by a test): `--permission-mode bypassPermissions`, `--permission-mode auto`, `--sandbox off`,
any `--dangerously-*` flag, a model or key flag, and task text.

### Grok Build-to-Codex invariant mapping

| Codex invariant (ADR-0010) | Grok Build |
| --- | --- |
| `--ask-for-approval never` | `--permission-mode dontAsk` (assumed: nothing outside the allowlist is approved, nothing prompts); never `bypassPermissions` or `auto` |
| `--sandbox workspace-write` | `--sandbox workspace` (assumed: writes confined to the working directory) plus the `--tools` allowlist of file tools; no shell in v1 (D2). A tool_use of any other tool fails the run with `grok_permissions` |
| `--ignore-user-config` | a private `HOME`; a `.grok` or `.env` entry in the workspace or any ancestor directory is rejected (`grok_workspace_config`) |
| `--ephemeral` | the private `HOME` is removed after the run, so no session, trust or credential cache survives |
| `--output-schema` + `--output-last-message` | `--json-schema` with `structured_output` of the final `result` record, validated strictly |
| `--json` | `--output-format stream-json` |
| `--no-daemon` | not applicable; telemetry and remote features off (`--no-telemetry`, D4) |
| never widen the sandbox | never `bypassPermissions`, `auto`, `--sandbox off` or `--dangerously-*`; a test pins the whole argv |

Detection follows the other adapters: an absolute executable `Binary`, `--version` (a dotted version, optionally after the
program name; assumed) and `--help` probes for the required flags (`-p`, `--output-format`, `--json-schema`,
`--permission-mode`, `--sandbox`, `--max-turns`, `--tools`, `--no-telemetry`), 10 seconds each, in a fresh private `HOME`
with no `environment_refs`, Darwin and Linux only. A missing required flag fails closed (`grok_unsupported_capability`);
the values (`dontAsk`, `workspace`) are not probed. No minimum version is enforced until the spike sets one.

### Result, progress and evidence

- Required result: the `structured_output` of the single `result` record with `subtype: success` and `is_error: false`,
  exactly `{summary, artifacts}` (non-empty `summary`, non-empty `ref`, optional string `name`), checked with the shared
  `cliproc.UniqueJSON`. A missing, malformed, oversized or duplicate result, an error flag or another failure subtype is
  `grok_result`; the subtype `error_max_turns` (assumed) is `grok_turn_limit`. Both cancel the child and accept no outputs.
- Any nonzero exit, including the CLI's inactivity timeout (assumed to exit nonzero), is `grok_process_exit`, also after a
  valid result. No exit status is treated as meaningful until the spike documents one.
- Progress is a projection of `stream-json` onto the existing F1.3 event types: `system/init` to `status
  session_started`; assistant `text` blocks to `text_delta`; `tool_use`/`tool_result` (by `id`/`tool_use_id`) of `Read`,
  `Glob`, `Grep` to `tool_call_started/finished`, of `Edit`/`Write` to `file_changed` (`provenance: reported`, only with a
  path confirmed inside the workspace and a successful result); the result to `status turn_completed`. No
  `command_*` events are produced, because no command tool is allowed. **No new event types and no event schema bump.**
  Thinking, tool inputs and outputs, the task echo, stderr, provider error text and task text are never projected.
- Tool boundary: a `tool_use` whose name is not in the allowlist (including an unreadable or missing name) fails the run
  with `grok_permissions` at once and cancels the child, whether or not a result follows. The stream cannot tell a
  rejected call from one that ran and failed, so the request alone is the failure.
- Skipped records: a record over 1 MiB is skipped without buffering. An oversized record whose head is a `user` record
  (a large tool result; assumed key order) is harmless. Any other skipped or unparseable record may have hidden a tool
  call: a later `tool_result` that matches no tracked call fails at once, and a run that otherwise succeeded fails at the
  end with `grok_permissions`, because nothing proves only allowed tools ran. When the result is missing as well,
  `grok_result` is reported. A duplicate tool id or a full table of 1024 pending calls is `grok_result`; any record after
  a valid result is rejected as ambiguous.
- Changed files come from the Git snapshot before and after, never from tool-reported paths.
- `node_evidence` records `adapter_id = "grok"`. New diagnostic codes: `grok_detection`, `grok_unsupported_platform`,
  `grok_unsupported_capability`, `grok_environment`, `grok_workspace`, `grok_workspace_config`, `grok_git`, `grok_start`,
  `grok_shutdown`, `grok_cancelled`, `grok_process_exit`, `grok_result`, `grok_permissions`, `grok_turn_limit`. All are
  additive values of existing fields.
- `Usage` and `RawMetadata` are `nil` until F3.10.
- Cancellation uses `internal/proctree`; descendants are in the group.

### Workspace configuration

A `.grok` or `.env` entry in the workspace root or in any ancestor directory up to `/` fails with
`grok_workspace_config` before the child starts and again after it ends (the Git guard keeps precedence). Until the spike
names the files that matter, the whole `.grok` entry is rejected. `GROK.md`, `AGENTS.md` and other context files are
untrusted context: the prompt says so and nothing is trusted from them.

**Home-directory configuration (owner decision A, 2026-11-30).** The CLI always runs with a private `HOME`, so it does
not read the real user's home-level configuration through `HOME`. When the ancestor walk reaches the real user's home
directory (supplied by the composition root, `cmd/agentplane`, symlinks resolved), it skips that CLI's user-level
entries there, the entries the CLI reads from `$HOME`: `.grok` (assumed). Every other entry in the home directory (here
`.env`), every other ancestor, and the workspace root itself, even when it is the home directory, still fail closed. An
unknown home skips nothing. **Residual risk:** the skip is safe only if the CLI does not reach the real home by another
path (its own ancestor lookup, an absolute path, or a variable other than `HOME`); the spike must confirm this, and
otherwise a skipped `~/.grok` could steer the run. For this CLI the risk is concrete: the configuration lookup assumed
above walks up from the working directory and may itself read `<real home>/.grok` for a workspace under the home
directory, and the whole `.grok` entry is skipped there because its project-level and user-level files are not yet told
apart. The walk compares symlink-resolved paths, so a symlinked workspace or bound cannot step past its boundary.

### Git control files

The invariant of ADR-0051 section 4 applies unchanged: the adapter runs the shared guard around the child, on every
outcome, and reports a change as `grok_git`, ahead of the run's own failure. The guard reaches the adapter as
`agent.GitGuard` through `Workspaces.GitGuard`; this adapter does not copy or re-implement it.

### CLI and capability contract

`agentplane run --adapter grok --grok-bin ABSOLUTE_PATH --redact-env XAI_API_KEY`, repeatable next to the other adapters;
ADR-0058 makes `--redact-env` mandatory for every set variable in `environment_refs`. `serve --grok-bin` is detection
only. One row in `cmd/agentplane/adaptertable.go` yields the flags, validation, remedies and the capability row.
`grok` joins the agent CLI table of ADR-0025 (4a): unconfigured it is an `agent_cli` row (`detected_no_adapter` or
`missing`, PATH lookup only, never executed); configured it is an `agent_adapter` row. The graph schema is unchanged:
`adapter: grok` is a value of the existing field. No bundled graph template is added (template rules S3/S7, ADR-0052).

## Open risks (trust boundary unknowns)

- The flag names and values are known only from third-party guides; `--tools`, `--no-telemetry` and the `dontAsk` /
  `workspace` semantics may not exist or may differ.
- Whether `--sandbox workspace` confines writes on Linux and macOS, and whether it constrains paths outside the workspace
  given in absolute form or through symlinks (for example `../`, `~/.grok`, the private `HOME`).
- Whether the CLI reads configuration from ancestor directories, from nested directories below the workspace, or from
  other names than `.grok` and `.env`; nested `.grok` directories below the root are not checked.
- The ancestor walk skips `.grok` in the invoking user's real home directory (owner decision A); a `~/.env` there still
  fails every run. Whether the CLI reads `~/.grok` by its own ancestor lookup, which the skip would let through, is a
  spike item.
- What telemetry and remote features ("remote workflows") send beyond the model call, and whether one switch turns all of
  them off.
- Whether `dontAsk` denies a non-allowlisted tool before it runs; the adapter only detects the request after the fact.
- The inactivity timeout can end long edits (`grok_process_exit`).

## Alternatives considered

- **ACP adapter (`grok agent stdio`, #224):** no place for the tool boundary, the workspace configuration rule or strict
  result validation. Rejected (D1, option B).
- **Shell inside `--sandbox workspace` or `strict` (D2, option B):** depends on an unverified sandbox; needs its own ADR.
- **Subscription OAuth in the real `HOME` (D3, option B):** would expose the user's configuration and widen the trust
  boundary.
- **Document and accept what is sent (D4, option B):** rejected while nothing is known about it.

## Consequences

### Positive

- Same neutral interface, event vocabulary, evidence model and cancellation semantics as the other adapters.
- The Git guard and the private directory are the shared implementations.

### Negative / trade-offs

- v1 agents cannot run commands; a Shell or test Gate node after the agent covers that.
- A model that merely requests a tool outside the allowlist fails the run, even if the CLI rejected the call.
- A Write whose record exceeds 1 MiB fails the run (`grok_permissions`), since the skipped record cannot be inspected.
- A repository (or a parent directory) holding `.grok` or `.env` cannot be used until it is removed.
- Everything protocol-specific is an assumption until the spike.

## Compatibility and migration

No graph, event schema or interface change. New CLI flags are opt-in; Codex, Claude Code, Cursor, Gemini and Shell
behavior is unchanged. The capability report gains a `grok` row (additive in version 1).

## Validation

- Deterministic: fake CLI tests mapped in `docs/features/F1.2e-grok-build-adapter.md`.
- Pending spike: `docs/validation/F1.2e-grok-build-spike.md` (NOT RUN).
- Pending real smoke: AC10 (`docs/validation/F1.2e-grok-build-smoke.md`, NOT RUN). Without it F1.2e stays `in_progress`.

## Amendment 2026-12-26: Claude Code and Cursor files and scanners

Implemented as recommended; owners may object in review.

A repository does not configure the CLI. The vendor's settings reference
(<https://docs.grok.com/build/settings/reference>) says the CLI also scans Claude Code and Cursor files, with every
compatibility scanner on by default. So:

- The workspace configuration list also holds `.claude/settings.json`, `.claude/settings.local.json`,
  `.cursor/hooks.json`, `.cursor/mcp.json` and `.mcp.json` (root and ancestors, before and after the child). In the
  real user home the two Claude files, `.cursor/hooks.json` and `.cursor/mcp.json` are skipped (owner decision A);
  `.mcp.json` and `.env` are still checked there.
- The child environment also sets `GROK_{CLAUDE,CURSOR}_{SKILLS,RULES,AGENTS,MCPS,HOOKS}_ENABLED=false`, the ten
  variables that page names, and `environment_refs` may not name them. So the CLI no longer reads `CLAUDE.md` or
  Cursor rules as compatibility context.

Still assumed, since no spike or smoke ran: that the CLI honours these variables in this invocation, and which files
each scanner reads.
