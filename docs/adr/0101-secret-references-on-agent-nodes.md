# ADR-0101 - Secret references on Agent nodes

**Status:** accepted (owner, 2026-12-31, #740 D7 = A)
**Date:** 2026-12-30
**Number:** first written as ADR-0099; renumbered because F3.5a also took 0099.
**Feature:** F3.8 (`docs/features/F3.8-secrets-references.md`, section "Agent grants")
**Amends:** [ADR-0029](0029-secret-references-and-execution-policy.md) decision 2 (the Agent deferral)
and its section "Secrets must not reach an Agent over data edges"
**Related:** ADR-0051, ADR-0053 to ADR-0057 (login of each agent CLI), ADR-0058 (`environment_refs` must be
redacted), ADR-0062 and ADR-0080 (keys in the desktop app), ADR-0066 (model tiers), ADR-0070 (resume), ADR-0081
(Claude account token), ADR-0086 (unobserved scan)

The product owner chose the options below on 2026-12-30. The owner accepted the ADR on 2026-12-31 (#740 D7 = A).

## Owner decisions (2026-12-30)

1. The small version is built now: `secret_env` on Agent nodes for login keys only, in small steps.
2. An agent may hold only the login key of its own program.
3. An agent that holds a secret may feed the next agent after a check that its output does not contain the secret.
   This relaxes the flow rule for Agent sources only, and it comes with the check (task G3). Until then the rule of
   ADR-0029 holds for every source.
4. Codex stays out until a spike with the real CLI (task G6).

## Context

ADR-0029 planned `config.secret_env` for Shell and Agent nodes. F3.8 shipped it for Shell nodes only and left Agent
nodes to a Codex spike that was not run. An Agent node gets its key today through `environment_refs`, which names a
variable of the runner. ADR-0058 makes `run` and `serve` refuse such a name unless `--redact-env` lists it.

What an agent CLI can use a secret for, with the adapters as they are:

| Use | Works? | Why |
| --- | --- | --- |
| Login of the CLI to its model provider | yes | each CLI reads its key from the environment |
| A token for a tool the agent runs (`gh`, a deploy script) | no | every adapter except Codex has no shell; Codex runs commands in its own sandbox |
| A key for an MCP server | no | every adapter except Codex turns MCP off; the Codex adapter ignores the user's configuration |

So the gain over `environment_refs` is limited to the login key. For that key it is:

- the value is masked without `--redact-env`; nothing to remember on the command line;
- a missing or empty key stops the run before any step, not when the step starts;
- the variable may have another name in the runner, so two steps can use two keys of the same provider;
- the changed files of the step are searched for the value, and enforce mode blocks a hit;
- no other step can name the backing variable (`E_SECRET_AMBIENT_BYPASS`);
- a later keychain provider (F3.8b) works for agents without another graph change.

In the desktop app the first point is already covered by F2.14. The gain is real and small.

## Decision

1. **Login only.** `secret_env` on an Agent node carries the login key of its CLI. An adapter declares the variable
   names it accepts; every other name is refused. The names are those of the adapter table (ADR-0062 decision 2):

   | Adapter | Accepted names |
   | --- | --- |
   | `claude` | `ANTHROPIC_API_KEY` or `CLAUDE_CODE_OAUTH_TOKEN`, not both |
   | `cursor-agent` | `CURSOR_API_KEY` |
   | `gemini` | `GEMINI_API_KEY` |
   | `grok` | `XAI_API_KEY` |
   | `copilot` | `COPILOT_GITHUB_TOKEN` or `GH_TOKEN`; not both when one comes from `secret_env` |
   | `opencode` | only the key variable of the provider of `--opencode-model`, see below |
   | `codex` | none (decision 7) |

   OpenCode's provider is the part of the model before the first `/`. Its variable is that name in upper case, `-` as
   `_`, plus `_API_KEY`, unless the provider catalogue that OpenCode uses (Models.dev, read on 2026-12-30) documents
   another one: the adapter keeps a short table of those, listed in `docs/cli.md`. `github-copilot`, `google-vertex`,
   `cursor`, `gemini`, `codex`, a name the adapter reserves and a run without a model take none.

   In a loop with tiers, OpenCode gets a variable that is also another program's login name only when it is the
   documented key of its own model's provider: `ANTHROPIC_API_KEY` for `anthropic`, `XAI_API_KEY` for `xai`. That attempt signs in to that provider with it, so it is the login of the OpenCode
   run itself, and owner decision 2 holds. With any other provider, the OpenCode attempt gets none of those names.
   Each provider has one variable, so an attempt never holds two keys: `google` takes `GOOGLE_GENERATIVE_AI_API_KEY`,
   not the `GEMINI_API_KEY` of the Gemini CLI.

2. **Refused before anything is read.** A name the adapter does not accept, and an adapter that declares none, fail
   preflight with the existing `secret_delivery_unsupported`. `graph validate` knows no adapter and does not report
   it. In a loop with tiers each variable must be accepted by at least one tier, and an attempt gets only the
   variables its own adapter accepts.
3. **Delivery.** The value goes from the run's memory into the environment of the CLI process, for each attempt. It is
   never in argv, the prompt, a file, the private `HOME`, a capability probe or the loop's Gate. Rules an adapter
   applies to a login variable (the Claude mode choice and the empty-token guard of ADR-0081) apply to the delivered
   value, whichever field named it.
4. **`environment_refs` stays.** It keeps its meaning and the ADR-0058 rule. One variable may not come from both
   fields (`E_SECRET_ENV_COLLISION`). `secret_env` values need no `--redact-env`.
5. **An Agent's output is checked before it is accepted.** When an Agent node holds a secret, each declared output of
   an attempt is searched for that node's values, in every form the redactor knows, before the Gate reads it. A hit
   fails the node with the diagnostic code `agent_output_holds_secret`, which names the port and the secret, without
   a retry. Nothing is accepted and nothing flows on.
6. **The flow rule for Agent sources.** Because of decision 5, an Agent that holds a secret may feed another Agent.
   `E_SECRET_FLOWS_TO_AGENT` stays as it is for Shell sources: a command may print its secret on purpose, and its
   output is not checked. Without this change `plan -> implement -> review` could not use `secret_env` at all.
7. **Codex waits for its spike.** The vendor's configuration reference says that commands Codex starts keep variables
   whose names contain KEY, SECRET or TOKEN unless a setting is changed. Whether the adapter can pin that setting has to be
   shown with a real CLI. Until then the Codex adapter accepts no secret, and its login stays as in ADR-0010. The
   other adapters do not need the spike of F3.8 Decision 6.
8. **Policy.** The rules of ADR-0029 apply unchanged. Enforce mode requires `network` to be declared for a node
   that holds a secret; an Agent can only declare `network: on`, because `off` is not enforceable for it
   (F3.9b T10). The report and `policy_evaluated` list the secret by name.
9. **Blast radius.** A non-empty Agent `secret_env` is L3 with reason `secret_assigned`, as for Shell.
10. **No new event schema and no graph `schema_version` bump.** Every fact uses an existing event. If the
    implementation finds that one is needed, it takes the next free number at that time.

### What is promised, and what is not

Promised: only the assigned node's process gets the value; the values and forms the redactor knows are masked in what
Tarmind records and shows; a checked output that holds the value is not accepted; a value in a changed file is
reported, and blocks the node in enforce mode.

Not promised: an agent CLI sends its context to a remote model and has the network. A process can read its own
environment, and what it reads it can send. Tarmind cannot see or stop that. Use a key with the smallest scope and a
spending limit, and revoke it if a run reports it. Redaction and the output check do not recognize a value that was
split, hashed or transformed in another way.

## Alternatives considered

### Alternative A: keep `environment_refs` only

Pros:

- No work; the desktop app already masks the keys.

Cons:

- No workspace search, no early failure, no second key, and a keychain provider would need this design anyway.

### Alternative B: any variable on any Agent node

Pros:

- Ready for tools and MCP servers.

Cons:

- No adapter offers a use for it today, so such a value would only be exposed. Least privilege says no.

### Alternative C: keep the flow rule for Agent sources too

Pros:

- No new check; the strictest rule.

Cons:

- Two Agent steps in a row could not use `secret_env`, so people would stay with `environment_refs`, where an output
  goes to the next Agent with no check at all.

### Alternative D: mask the output instead of failing

Pros:

- The run goes on.

Cons:

- An accepted output would differ from what the agent returned, and JSON cannot be masked safely. An agent that
  returns its own key is a finding for a person.

## Consequences

### Positive

- A login key is safe to use by default, without a flag.
- The Shell rules, events and stored formats do not change.

### Negative / trade-offs

- The gain is small until the keychain provider exists.
- When one node gets a key through `secret_env`, every other node that names the same variable in `environment_refs`
  must be changed too, or validation refuses the graph.
- A very short secret can match ordinary output and fail the node.
- Codex users gain nothing yet.
- A resume uses the value it reads. A value replaced since the first process is no longer masked or searched
  (F3.3-Q15, spec requirement 24). The files an interrupted node run can have left in a shared workspace are searched for the
  present values before a retry (ADR-0029 amendment 2026-12-31, #722, accepted 2027-01-01).

## Compatibility and migration

A graph without Agent `secret_env` keeps its hash, events and behavior. A graph with it was invalid before.
`E_SECRET_ENV_AGENT_UNSUPPORTED` is removed. Older versions refuse the new graphs, which is the safe direction.
A resume resolves the secrets again; nothing about a value is stored.

The keychain provider (F3.8b) fits without a change here: an adapter receives a resolved value and does not know its
source.

## Validation

Criteria F3.8-AC3 to F3.8-AC10, proven with stand-in CLIs and fake values. They show what Tarmind delivers, records
and refuses. That a real CLI accepts its login variable is shown only by each adapter's own smoke test.
