# ADR-0081 - Claude Code adapter: authentication with a Claude account token

**Status:** accepted, pending spike. The owner ticked decisions 1 = A, 2 = A and 3 = A of
[#382](https://github.com/Neuvelia/agent-plane/issues/382) on 2026-12-22; they are D1, the `--setting-sources ""`
flag choice of D2, and D5 below. Three implementation choices go beyond the ticked options and are proposed with
the pull request that closes #382; the owner accepts them by merging it: the both-names refusal (D3), the adapter
constant `CLAUDE_CODE_DISABLE_CLAUDE_MDS=1` (D2) and `Detect` requiring `--setting-sources` (D4); merging also
accepts the managed-settings gap documented under Consequences. On 2026-12-22 the owner also chose, in the
pull-request review (option A), the fail-closed guard of D6 for account-token mode until the spike result is in.
**Date:** 2026-12-22
**Amends:** [ADR-0051](0051-claude-code-process-permissions-and-evidence.md) D3 (configuration isolation), D6
(authentication) and Alternative D (OAuth subscription authentication);
[ADR-0062](0062-desktop-agent-provider-keys-from-login-environment.md) decision 2 (the `claude` row of the
provider table)
**Related:** [ADR-0058](0058-agent-environment-refs-must-be-redacted.md) (every set `environment_refs` name must
be redacted), ADR-0051 D5 (private `HOME`/`CLAUDE_CONFIG_DIR`, unchanged)
**Feature:** F1.2b (criteria F1.2b-AC12 .. AC16)

## Context

ADR-0051 D6 lets the Claude Code adapter authenticate only through `ANTHROPIC_API_KEY`, and D3 runs the CLI with
`--bare`. A person who uses Claude Code through a Claude account (Pro, Max, Team: `claude` signed in with
`/login`) and has no pay-per-token API key cannot run a Claude Code Agent node, from the CLI or from the desktop.
The F2.14 manual macOS check (2026-12-21) hit this. ADR-0051 rejected account sign-in for v1 (Alternative D)
because the `/login` credential lives under the real `HOME` or in the macOS keychain, which D3 and D5 keep away
from the CLI.

Claude Code can mint a long-lived account token for unattended use (`claude setup-token`) and reads it from the
environment variable `CLAUDE_CODE_OAUTH_TOKEN`. Unlike `/login`, this needs neither the real `HOME` nor the
keychain.

### What the published CLI says (static reading, 2026-12-22)

The package `@anthropic-ai/claude-code` 2.1.355 and its platform package `@anthropic-ai/claude-code-linux-x64`
2.1.355 were downloaded from the npm registry with `npm pack` and read as data. Only `--version` and `--help` were
run, with no credential, in an empty environment with a temporary `HOME`. Findings (recorded in
`docs/validation/F1.2b-claude-code-spike.md`, addendum of 2026-12-22):

1. `claude --help` describes `--bare` as: "Anthropic auth is strictly ANTHROPIC_API_KEY or apiKeyHelper via
   --settings (OAuth and keychain are never read)". `--bare` therefore **refuses** account-token authentication:
   #382 decision 2's condition holds.
2. `setup-token` is a subcommand ("Set up a long-lived authentication token"), and the binary's own messages tell
   the user to "use `claude setup-token` and set CLAUDE_CODE_OAUTH_TOKEN for unattended jobs".
3. Precedence: the binary's messages say that an Anthropic API key, an auth token or a key helper "decides before"
   a claude.ai login, and that a session "authenticating with the ANTHROPIC_API_KEY environment variable, which
   takes precedence over a claude.ai account". When both variables are set, the API key wins. The bundled code is
   not readable as plain JavaScript, so the exact resolution order was not traced.
4. `--setting-sources <sources>` ("Comma-separated list of setting sources to load (user, project, local)"),
   `--strict-mcp-config` and every other flag of the ADR-0051 argv are in the help text. The adapter's `Detect`,
   run against this binary with its adapter environment (no `PATH`, private `HOME`), reports it available as
   version 2.1.355.
5. The binary contains the switch name `CLAUDE_CODE_DISABLE_CLAUDE_MDS`. `--bare` also skips "CLAUDE.md
   auto-discovery"; `--setting-sources` does not mention CLAUDE.md.

A static reading is not a spike: no run with a token was made, and the spike and the real smoke stay NOT RUN.

## Decision

1. **Mechanism (owner decision 1 = A).** An Agent node authenticates with a Claude account by naming
   `CLAUDE_CODE_OAUTH_TOKEN` in `config.environment_refs`. The person creates the token with `claude setup-token`
   and puts it in the environment of `agentplane run` or of the desktop app (ADR-0062 decision 7 remedies; since
   ADR-0080 the desktop also reads a name missing from its own environment from the login shell). The
   adapter delivers the value only through the child's explicit environment, as any `environment_refs` value: never
   in argv, stdin, a file or the private `HOME`. ADR-0058 applies unchanged: `run` refuses unless `--redact-env`
   names it. The private `HOME`/`CLAUDE_CONFIG_DIR` (D5), the stripped environment, the Git guard and the tool set
   stay as they are.
2. **Isolation without `--bare` (owner decision 2 = A).** Because `--bare` never reads OAuth (finding 1), the
   account-token mode replaces `--bare` with the ADR-0051 reserve `--setting-sources ""`, next to the
   `--strict-mcp-config` every mode already passes. The API-key mode keeps `--bare`; its argv and environment are
   byte-for-byte those of ADR-0051. To keep D3's "no project `CLAUDE.md`" without `--bare`, the account-token mode
   also sets the adapter constant `CLAUDE_CODE_DISABLE_CLAUDE_MDS=1` (finding 5; the name is ASSUMED until the
   spike), which becomes a reserved name that `environment_refs` may not override.
   ASSUMED(spike): an empty `--setting-sources` value loads no user, project or local settings file. The help text
   only says "Comma-separated list of setting sources to load"; the binary also holds the message "Invalid
   --setting-sources flag", so an empty value could instead be refused (the run then fails with
   `claude_process_exit`: fail closed) or, worse, read as "default" (all sources: fail open, the workspace's
   `.claude/settings.json` and its hooks would load). A static reading cannot tell; the spike item in
   `docs/validation/F1.2b-claude-code-spike.md` (hostile workspace settings file and hook) is the gate, and until
   it passes account-token mode must not be described as isolated like `--bare`.
3. **Mode rule.** The mode is chosen from the names in `environment_refs`, before any value is read:
   - `CLAUDE_CODE_OAUTH_TOKEN` named, `ANTHROPIC_API_KEY` not named: account-token mode;
   - both named: the node fails before the child starts with `claude_environment`, whose message names both
     variables and says to name exactly one. The CLI would pick the API key (finding 3), so naming both would
     silently bill the key while the graph suggests an account; refusing keeps the choice visible in the graph;
   - otherwise (the API key or neither named): API-key mode, today's behaviour.
4. **Detection.** `Detect` runs without `environment_refs` and cannot know the mode, so its required flags are
   those of both modes: `--bare` and `--setting-sources` (plus the existing list). A CLI without either fails
   closed with `claude_unsupported_capability`.
5. **Desktop (owner decision 3 = A).** The `claude` row of the adapter table lists
   `providerEnv: [ANTHROPIC_API_KEY, CLAUDE_CODE_OAUTH_TOKEN]` (amends ADR-0062 decision 2, whose rule "changing a
   row means amending that adapter's ADR and the row together" this ADR follows); the desktop's fallback copy
   `desktop/electron/knownProviderEnv.json` lists the same names. Settings, Agents and the New run summary show the
   token's name like any agent environment name ("set" / "not set in the app's environment" with the ADR-0062
   remedies). As for the API key, the desktop keeps the name in the sidecar environment while the `claude` adapter is
   configured and passes it as `--redact-env` when it is set, and strips it from the sidecar environment otherwise.
   No new UI.
6. **Fail-closed guard until the spike (owner decision 2026-12-22, option A).** D2's empty-value semantics are
   ASSUMED, and if the CLI read `--setting-sources ""` as "all sources" the workspace's settings files and their
   hooks (arbitrary commands, outside ADR-0051's no-Bash rule) would load. Until the spike settles it, the adapter
   refuses account-token mode, before the CLI starts and on every attempt (every attempt is a new `Execute`, so
   a file the agent wrote in attempt 1 refuses attempt 2), when:
   - the directory the CLI runs in (the canonical workspace, or the linked worktree with `isolation: worktree`)
     has `.claude/settings.json` or `.claude/settings.local.json`. Entries are inspected with `lstat`: a symlink,
     a directory or any other entry under those names refuses, and so does a `.claude` that is itself a symlink
     or cannot be inspected. A regular file named `.claude` holds no settings and does not refuse. The failure is
     `claude_environment`; its message names the entry relative to the workspace, never its content, and says
     that the guard is lifted once the spike verifies `--setting-sources ""` or that `ANTHROPIC_API_KEY` can be
     used instead;
   - `CLAUDE_CODE_OAUTH_TOKEN` is set but empty or whitespace only, which the CLI could treat as no token and fall
     back to another credential source such as the keychain. The message names the variable only.

   The guard closes the fail-open case of D2 for the workspace-controlled settings files. It does not cover the
   managed (policy) settings or the keychain, which stay spike items (table below), nor a file another process
   writes between the check and the CLI's start (Agent nodes in a shared workspace are scheduled one at a time,
   ADR-0015; a parallel Shell node is not). **Exit condition:** the spike item "does `--setting-sources ""` load
   project settings or hooks" in `docs/validation/F1.2b-claude-code-spike.md` passes (no marker file); lifting
   the guard is then a change to this ADR's D6 recorded with that spike result. API-key mode has no guard: `--bare`
   skips settings-file hooks, and an empty `ANTHROPIC_API_KEY` cannot fall back to OAuth or the keychain under
   `--bare` (it is delivered as today).

## Alternatives considered

### Alternative A: the real `HOME` or keychain so that `/login` works (#382 decision 1 = B)

Pros:

- No token to create.

Cons:

- Weakens D3 and D5: the CLI would read the person's settings, hooks, plugins and `CLAUDE.md`. Not chosen.

### Alternative B: keep API key only (#382 decision 1 = C)

Pros:

- No change.

Cons:

- A subscription-only user cannot run Claude Code nodes. Not chosen.

### Alternative C: let the CLI's precedence decide when both names are set

Pros:

- No new error.

Cons:

- The graph would name an account while the API key is billed, and the precedence is the CLI's, unproven by a
  run. Rejected for the explicit `claude_environment` error.

### Alternative D: `--restricted` instead of `--setting-sources ""`

Pros:

- Also confines file tools and refuses `bypassPermissions`.

Cons:

- Not the owner's choice (#382 decision 2 = A names `--setting-sources ""`), and it still loads managed settings
  and `--settings`. Kept in reserve for the spike, as in ADR-0051.

## Consequences

### Positive

- A person with a Claude account and no API key can run Claude Code Agent nodes from the CLI and the desktop.
- The token is handled like the API key: named in the graph, delivered only through the environment, redacted.
- The API-key path is unchanged.

### Negative / trade-offs

- Account-token mode does not pass `--bare`, so it no longer gets what only `--bare` disables: LSP, plugin sync,
  attribution, auto-memory, background prefetches and keychain reads. Auto-memory and plugin state go to the
  private, removed `CLAUDE_CONFIG_DIR`; with no settings source no plugin is enabled. On macOS the CLI may look at
  the keychain; the private `HOME` hides the person's `~/.claude` files but not the login keychain itself, and the
  binary's messages say an environment token is kept "instead of adopting the stored credential". Whether a
  keychain read happens is a spike item.
- `CLAUDE_CODE_DISABLE_CLAUDE_MDS` is taken from the binary's strings, not from documentation or a run.
- `Detect` now also requires `--setting-sources` for API-key users. Claude Code 2.1.355 has it; a CLI that has
  `--bare` but not `--setting-sources` (none is known) now fails detection even for API-key graphs. This is chosen
  so that detection never reports a CLI on which account-token graphs would fail at run time.
- Desktop: a token that is set in the app's environment is kept in the sidecar environment while the `claude`
  adapter is configured, even when graphs use the API key; it is redacted and reaches only Agent nodes that name it.

### What `--bare` blocked and what blocks it in account-token mode

| Source `--bare` skips (ADR-0051 D3) | Account-token mode | Status |
| --- | --- | --- |
| User settings, hooks, plugins (`~/.claude`) | private `HOME`/`CLAUDE_CONFIG_DIR` (D5) and `--setting-sources ""` | private HOME: as in API-key mode |
| Workspace `.claude/settings.json`, `.claude/settings.local.json` and their hooks, permission rules, `env`, `apiKeyHelper`, enabled plugins | `--setting-sources ""`, and the D6 guard refuses the run while either entry exists | guarded (D6); `--setting-sources ""` ASSUMED (D2) |
| Workspace `.mcp.json`, MCP servers from any settings file or plugin | `--strict-mcp-config` (every mode) | ASSUMED as in ADR-0051 |
| `CLAUDE.md`, `CLAUDE.local.md` in the workspace and its parents | `CLAUDE_CODE_DISABLE_CLAUDE_MDS=1` | ASSUMED (name from strings) |
| Workspace skills, slash commands | `--disable-slash-commands` (help: "Disable all skills and commands", every mode) | ASSUMED as in ADR-0051 |
| Workspace subagents (`.claude/agents`) | no agent tool in `--tools` (every mode) | as in ADR-0051 |
| Auto-memory, plugin sync, LSP, attribution | private, removed `CLAUDE_CONFIG_DIR`; no plugin is enabled without a settings source; `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` | not switched off, contained |
| macOS login keychain | not blocked: the private `HOME` does not hide it; an empty token is refused (D6) | spike item |
| **Managed (policy) settings** of the machine (`/Library/Application Support/ClaudeCode/`, `/etc/claude-code/`) and the hooks, permission rules, `env` and plugins they set | **not blocked**: `--setting-sources` cannot exclude policy settings, and `--bare`'s skip of settings-file hooks is lost | gap, documented |

The managed-settings gap is documented, not closed, and like D3 and D4 it is accepted by merging: those files are installed by the machine's administrator, not by
the workspace or the graph, so they are not the untrusted input ADR-0051 D3 guards against, and no CLI flag short of
`--bare` excludes them. A machine with a managed MCP configuration already fails `--strict-mcp-config` in every mode (binary
message "You cannot use --strict-mcp-config when an enterprise MCP config is present").
Every workspace-controlled source in the table is covered, by a flag whose semantics the spike must confirm; the
settings files, the one source whose failure would run commands, are also refused outright by the D6 guard.

## Compatibility and migration

No graph schema, event schema or interface change; `CLAUDE_CODE_OAUTH_TOKEN` is a value of the existing
`environment_refs` field. Graphs that name only `ANTHROPIC_API_KEY` (or nothing) run exactly as before. A graph that
names `CLAUDE_CODE_DISABLE_CLAUDE_MDS` in `environment_refs` is now refused as naming an adapter-owned variable.
`agentplane adapters --json` lists one more name for `claude` (additive in version 1).

## Validation

- Deterministic (fake CLI): `internal/agent/claudecode/auth_test.go` (token mode argv and environment, the token
  only in the environment, API-key argv unchanged, both names refused before the child starts, detection requires
  both modes' flags); `cmd/agentplane/claude_token_test.go` (an echoed token is masked in events, the result and
  the store); `internal/agent/claudecode/settingsguard_test.go` and
  `cmd/agentplane/claude_token_test.go::TestCLIAccountTokenGuardFailsTheNodeWithAStructuredCode` (the D6 guard,
  F1.2b-AC16); `cmd/agentplane/adapterscmd_test.go` and `knownproviderenv_test.go` (catalogue).
- Real CLI (F1.2b-AC15, NOT RUN): the owner's manual check on macOS with a token from `claude setup-token`,
  `ANTHROPIC_API_KEY` unset, and the `docs/validation/F2.14-desktop-agents.md` graph naming
  `CLAUDE_CODE_OAUTH_TOKEN`. The ADR-0051 spike adds whether `--setting-sources ""` with `--strict-mcp-config`
  skips a hostile `CLAUDE.md`, hook and settings file in the workspace (the gate for the ASSUMED empty-value
  semantics of D2), whether the CLI reads the keychain in this mode, and whether a managed-settings hook runs.

## Amendment 2026-12-26: the project settings guard covers both modes

Implemented as recommended; owners may object in review.

D6 applied the workspace settings rule to account-token mode only and left API-key mode unguarded on the premise that
`--bare` keeps project settings out. The vendor's permissions page (<https://code.claude.com/docs/en/permissions>)
says that `--bare` skips project hooks, skills, commands, subagents and `.mcp.json` servers, but that the project's
`env` block and helpers such as `awsAuthRefresh` in its settings files still apply. So the rule is now mode
independent: **a repository does not configure the CLI**. Before the child starts, on every Execute, a workspace with
`.claude/settings.json` or `.claude/settings.local.json` (same `lstat` rules as D6) fails with `claude_environment`
whatever credential is named. The message names the entry only and suggests removing it, not another credential mode.
The blank-token rule stays account-token only. argv and environment are unchanged in both modes.

The exit condition is now: a spike shows that the CLI, with the flags the adapter passes, loads nothing from project
settings, in the mode concerned. Still assumed, since no spike or smoke ran: the flag semantics of both modes, and
that these two files are the only project settings the CLI loads.

