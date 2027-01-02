# ADR-0029 - Secret references and execution policy v0

**Status:** accepted (owner, 2026-11-26); the F3.9 execution-policy part is accepted as the design and is not implemented yet
**Date:** 2026-11-17
**Amended by:** ADR-0101 (accepted 2026-12-31): `secret_env` on Agent nodes
**Features:** F3.8 (`docs/features/F3.8-secrets-references.md`), F3.9 (`docs/features/F3.9-execution-policy-v0.md`)

## Context

Tarmind (in code today: agentplane) runs commands and coding agents with the full authority of the user.
Redaction today is an opt-in list of exact values (`--redact-env`), unrelated to which node may use a value.
F1.8 detects out-of-scope writes after the fact; F3.1 isolates worktrees but is not a sandbox, and both defer
confinement to F3.9. Secret handling and permissions are one trust question: if secrets were resolved by a
separate path from policy, a secret could reach a node the policy does not admit. The dependency policy also
forbids new Go dependencies without strong justification, so enforcement must use the standard library, the
kernel and the OS.

## Decision

1. **One pipeline, one order, before `run_started`.** Validate graph, evaluate policy (pure), probe platform,
   decide per-permission enforcement, deliver-or-deny each secret grant, resolve only admitted secrets, build the
   redaction set, print the permissions report. Failures are preflight diagnostics, not events. Secret providers
   are reachable only from this pipeline; an architecture test enforces that only the composition root imports
   providers and platform enforcement.
2. **Graph holds references only.** Additive optional top-level `secrets` (`name -> {secret_ref}`) and
   `config.secret_env` (env name -> secret name) on Shell and Agent nodes (Agent deferred: C4.0 review #138 F-2; validation returns `E_SECRET_ENV_AGENT_UNSUPPORTED` until the Codex spike, F3.8 Open question 6); additive top-level `policy` and
   `config.policy`. No graph `schema_version` bump (as `units`). Graph defaults restrict but never grant secrets;
   a node value may only narrow a default.
3. **Secret delivery is environment-only, per node run, resolved once in process memory.** Never argv, file,
   prompt, event, store or API. First provider `env` (`env/NAME`); `local` is reserved for the OS keychain
   (F3.8b via fixed OS tools, no Go dependency).
4. **Redaction set is derived from resolved values**, in addition to `--redact-env`, including Base64 and
   hex and percent-encoded forms (Base64 for all three byte alignments) as defense in depth. Empty or unredactable values fail preflight instead of being
   skipped. Redaction is described as best effort, never a guarantee.
   Amendment of 2026-12-30: a value with surrounding white space also has the forms of the value without it, when
   that is at least 8 bytes. The workspace scan searches such a value without it too.
5. **Ambient-bypass closure.** A variable backing a secret reference named through `env_allowlist`,
   `environment_refs`, `env` or `input_env` of a node not assigned it is a preflight error in every mode, including the default audit mode: a
   correctness rule, not an enforcement level.
6. **Closed enforcement vocabulary:** `prevented`, `contained`, `delegated`, `detected`, `unobserved`,
   `unenforceable`. Docs, CLI and UI must never collapse them into "sandboxed". Each permission records `state`
   (what the machine can do) and `applied` (whether the mode enforces it), so an audit run never shows
   "prevented" for something that was not prevented. Decided 2026-11-17 (lead, delegated by the product owner); the team may revisit.
7. **Modes.** `audit` blocks nothing and records; `enforce` fails closed: a request that is not `prevented`,
   `contained` or `delegated` is a preflight error, and a node is never run less confined than reported. The
   runner may strengthen the mode (`--policy-mode`), a graph can never weaken it.
8. **Mechanisms (stdlib only).** Launcher checks for `shell` and `commands` (resolve once to an absolute path,
   check and launch that path). Linux Shell `paths.write` through a self re-exec helper applying Landlock at
   directory granularity; `network: off` through user plus network namespaces via `SysProcAttr.Cloneflags`.
   Agent: network and workspace confinement delegated to the Codex sandbox (pinned explicitly), path scope
   `contained` by F3.1 integration refusal and `detected` by F1.8; enforce requires `isolation: worktree` for
   Agent `paths.write`. Windows: launcher enforcement and full secret model; `paths` and `network` are
   `unenforceable`/`unobserved` (AppContainer or restricted tokens deferred to F3.9e). Both Landlock and Codex
   pinning are gated by spikes recorded under `docs/validation/` before implementation.
9. **Violation handling.** Blocked node fails with kind `policy_blocked`, a typed `policy_violation` fact and a
   red `execution_policy` Check Result; not retried by a correction loop; accepted siblings untouched. New
   facts `policy_evaluated` (carrying secret assignment names only) and `policy_violation` ride one event
   schema bump: event schema 14 (proposed; next free number confirmed at merge; F2.8b = 12,
   F3.4 = 13, Decided 2026-11-17 (lead, delegated by the product owner); the team may revisit).
10. **Ports.** Consumer-owned `runtime.SecretResolver` and `runtime.PolicyEnforcer`, composed by the CLI like
    `WorkspaceManager`. Policy evaluation and the path matcher are domain code shared with the F1.8 scope Gate.
11. **Delivery capability, fail closed.** An executor that can hand secrets to a node process declares the
    optional `runtime.SecretReceiver` (`ReceivesSecrets(nodeType) bool`). Preflight rejects a graph that assigns
    a secret to a node type the executor does not receive (`secret_delivery_unsupported`) instead of dropping
    the value. Resolved values travel to the node as a `secrets.Env` held by the run machine, not through
    `Options`, results, events or the store. Added during F3.8 implementation (C4.2); no new decision about
    scope or trust.

## Alternatives considered

### Separate secrets and policy features, each with its own preflight

Pros: smaller independent changes.
Cons: allows the ordering bug this ADR exists to prevent; two reports; two redaction sources.

### Keychain as the first provider

Pros: no secret in the runner environment.
Cons: three platform implementations before any value; the roadmap allows env first; the provider port keeps it open.

### Third-party sandbox library or container runtime

Pros: stronger, broader confinement.
Cons: new dependency and distribution weight, conflicts with local-first simplicity and the dependency policy;
reconsider for managed runners (F6.1).

### Default-deny policy

Pros: true least privilege.
Cons: breaks every existing graph and Agent adapter; recommended for v1 under enforce.

## Consequences

### Positive

- A secret cannot reach a node policy does not admit; the user consents to one report.
- Honest, per-platform statements of what is stopped, contained, delegated or only seen.
- No new dependencies; existing graphs and hashes are unchanged.

### Negative / trade-offs

- Windows has weak path and network enforcement in v0.
- Landlock helper adds a self re-exec path that needs careful hardening.
- Delegated Agent confinement depends on the vendor sandbox version.
- Reads, descendants of the node command and exfiltration by a granted process remain out of reach.

## Compatibility and migration

Graphs without `policy` or `secrets` behave and hash identically. Readers of older event schemas see no new
facts. Later versions may promote these fields to first-class schema fields with a migration.

## Validation

Acceptance criteria in both specs: byte scans of the store directory and API responses for secret values;
filesystem-level assertions that enforced writes did not happen; unenforceable requests fail preflight in enforce
mode; Windows launcher tests; architecture test for provider/platform imports; spike reports for Landlock and Codex.

## Implementation notes (F3.8)

These notes record how F3.8 implemented this ADR. They change no decision; the status stays proposed until F3.9
and the T13 acceptance.

### Scope as implemented

F3.8 ships the `env` provider and Shell nodes only: the graph surface and validation, one preflight that resolves
assigned secrets and builds the redaction set, per-node environment delivery, redaction of events, results and the
CLI/API output, and the workspace scan as an audit fact. Agent `secret_env` is rejected by validation
(`E_SECRET_ENV_AGENT_UNSUPPORTED`) until the Codex spike. Event schema 14 defines `policy_evaluated` and
`policy_violation`, but the runtime does not emit them yet; the policy stage, enforcement modes, `secret_policy_denied`
and the `policy` graph fields belong to F3.9. Decision 11 (`SecretReceiver`, `secret_delivery_unsupported`) was added
during F3.8 implementation and needed no new decision about scope or trust. A graph or `--input` holding the resolved
value of an assigned secret fails preflight (`secret_value_in_graph`, `secret_value_in_input`); a secret declared
but assigned to no node is not resolved and is not checked.

### Run result redaction (C4.5)

The redaction set also covers the `run.Result` that `runtime.Run` returns, at one seam (`runMachine.snapshot`),
on copies only: accepted outputs and downstream inputs stay raw. Text-like outputs are masked, number, boolean
and JSON outputs are withheld rather than rewritten, and `Failure.Err` keeps `errors.Is` through a
wrapper without an `Unwrap` chain, and `errors.As` reaches only a masked copy of typed errors that implement
`Redacted(mask)` (`shell.ExecutionError`, `agent.ExecutionError`), never the raw cause. Only the first such type in the chain is exposed: types it wraps (for example
`shell.ExecutionError` under `agent.ExecutionError`) are not reachable through `errors.As`. `--redact-env` values are in the same set, so they now mask graph outputs
too. The CLI field `redacted` is additive; `cli_schema_version` stays 1. No new decision about contracts
beyond this addendum.

### Workspace scan wiring (C4.7b)

The runtime scans a granted node's changed files once, after its last attempt, and records a node-run scoped
`secret_in_workspace` Check Result. Until F3.9 it is an audit fact and never changes a node or run outcome.
Known gaps that F3.9 must close before enforcing: in a shared workspace the scan attributes neighbours' changes
(two granted nodes in one repository may both get a red result), so enforce mode must settle attribution before
blocking a node; and the red `reason` (`secret_found_in_workspace`) differs from the schema 14 fixture
(`secret_in_workspace_violation`) and is to be unified with the F3.9 policy reasons. Both gaps are settled by the
amendment "Secret violations and their attribution" at the end of this record.

### Secrets must not reach an Agent over data edges

Decided by the product owner after the reviews of PR #167 and PR #169. A node's accepted output is immutable and
flows raw to its dependents; the redaction of requirement C applies to recorded copies only. A granted child can
echo its secret, and any intermediate node can pass a value on, so no Agent node may be reachable over data edges
from a node with a non-empty `secret_env`. Graph validation rejects it with `E_SECRET_FLOWS_TO_AGENT`, one error
per (source, Agent) pair on the shortest path; shell, gate, human and agent nodes are not barriers. This is a
validation rule only: no event, schema or runtime contract changes, and no new ADR. Remaining, non-edge channels
are the shared workspace (a Shell node writes a file an Agent reads; detected after the fact by the workspace scan,
not prevented) and the approval context of a human node (redacted, not rejected).

## Amendment (accepted, 2026-12-22): secret violations and their attribution (F3.9a T6b)

**Decided by:** the owner, #414 decisions 3 = A and 4 = A; the `secrets` permission value is the change the F3.9 spec
("Secret violations") assigned to this amendment.
**Amended by:** [ADR-0086](0086-fail-closed-on-an-unobserved-scan-and-schema-24.md) (2026-12-23, #448): item 1 moves to
event schema 24, and an unobserved scan window blocks in enforce mode and is recorded in audit mode.

**Why.** Decision 9 blocks a node on a violation, and the F3.9 spec lists a `secret_in_workspace` hit as one. The
schema 14 vocabulary had no permission that names it, the workspace scan (C4.7b above) left attribution in a shared
workspace and its Check Result reason open, and enforce mode needs both settled before it blocks anything.

**Change.**

1. `policy_violation.permission` gains a fifth value, `secrets`, valid only with `reason: secret_in_workspace`. It is
   additive within event schema 14: no field or type changes, validation only accepts more than before, and no log
   written before this amendment holds it. `policy_evaluated` keeps exactly four permissions and carries secret
   assignments in its `secrets` section, never as a permission.
   *Superseded for the schema number on 2026-12-23 (owner decision 2 = A on #448,
   [ADR-0086](0086-fail-closed-on-an-unobserved-scan-and-schema-24.md)):* the value is no longer additive within
   schema 14. It is read from event schema 24 only, together with the new reason `scan_unobserved`, and a reader
   rejects either in a log stamped 14 to 23. ADR-0086 also lets `secrets` pair with `scan_unobserved`.
2. A red `secret_in_workspace` Check Result of a node run with a `policy_evaluated` record is also a
   `policy_violation` (`secrets`, `secret_in_workspace`, evidence: the redacted paths). Audit mode records it
   (`outcome: recorded`) and leaves the node's outcome unchanged. Enforce mode blocks the node (`outcome: blocked`,
   a red `execution_policy` Check Result, failure kind `policy_blocked`): its outputs are not accepted, its unit is
   not integrated, and the attempt that the scan followed closes as `execution_error` with no retry.
3. Attribution stays as F3.8 built it (decision 3 = A): the scan window sees every change in the node's workspace, so
   in a shared workspace every grant holder whose window saw the value is blocked, including one that did not write
   it (fail closed). A node with `isolation: worktree` has a window over its own worktree only and is attributed
   exactly. Narrowing shared-workspace attribution (per-node baselines) needs its own decision.
4. The Check Result keeps the reason the runtime emits, `secret_found_in_workspace` (decision 4 = A); the schema 14
   store fixture is aligned to it. `secret_in_workspace` stays the policy reason. Stored runs need no change.

**Consequences.**

- An enforce run can fail a node that only shared a repository with the node that leaked; the failure names the
  paths, so the fix is to isolate the nodes or to move the writer to its own workspace.
- A graph with secrets and no `policy` (audit) now records a `policy_violation` next to a red scan result; it already
  emitted `policy_evaluated` since F3.9a T4.
- Older binaries that read a log holding `permission: secrets` report it as an invalid event, as for any value they
  do not know; no such log could be written before. Since ADR-0086 (schema 24) an older binary reports such a log as an unsupported
  schema instead.

## Amendment 2026-12-26: the launcher rules hold the test_command Gate

Implemented as recommended; owners may object in review.

**What changed.** The command of a loop's `test_command` Gate (ADR-0042) is held to the `shell` and `commands`
permissions of the node that carries the loop, by the same launcher check as a Shell node's command, in an attempt
and in the F1.4c run before attempt 1. Enforce mode never starts a refused command: `policy_violation` (blocked),
a red `execution_policy` Check Result, `policy_blocked`, no retry. Audit mode records it, on Agent nodes too. A
runner that cannot apply the check to the Gate fails enforce preflight with `policy_unenforceable`. A Gate still
declares no policy of its own. No event or graph schema changes.

**Why.** The permissions report and `policy_evaluated` state `shell` and `commands` as `prevented` for a Shell
node, so the run has to apply them to every command it starts from the graph for that node.

**Not covered.** `paths.write` and `network` of the Gate's process, and what it starts itself (F3.9f, ADR-0068).
*Replaced in part by the amendment 2026-12-27 for `paths.write` of an isolated Agent node.*
*For a Shell node's enforced `paths.write` and `network: off` the Gate's process is held by F3.9f T4.*

## Amendment 2026-12-26: the forms of a redacted value

Implemented as recommended; owners may object in review.

**Why.** Tools commonly print a value as a JSON string, with other line endings, or one line at a time. The forms of
decision 4 did not include these, so a multi-line value such as a private key stayed readable.

**Change.**

1. From 8 bytes up, the forms also include the JSON string escaping, with and without HTML escaping.
2. A value of several lines also has its LF and CRLF spellings (raw and JSON escaped) and each line, without
   surrounding white space, of at least 8 bytes. Armor lines (`----...----`) are left out: every value of that kind
   shares them, so masking them would damage unrelated output.
3. The bound per value rises from 16 to 512 forms. Measured: a value has at most about 17 forms of the whole value;
   an RSA-4096 private key in PEM (3.2 KiB, about 50 lines) has 61; 512 holds PEM text of any size up to 16 KiB,
   such as a certificate chain. A value with more forms fails preflight with `secret_redaction_bound_exceeded`; it is never redacted in part.
4. The redactor indexes forms by first byte, so scan cost does not grow with the number of forms. Measured on one
   development machine with 64 KiB of Base64 text, the least favourable input: eight RSA-4096 keys (488 forms) scan
   at about 33 MB/s, against 0.7 MB/s without the index.

**Consequence.** A secret with more than about 500 distinct short lines that resolved before now fails preflight.

5. `--redact-env` values get the same forms and the same bounds of 16 KiB and 512 forms per value
   (diagnostic path `redact_env[<position>]`). This matters most where `--redact-env` is the only protection of a
   value, such as an Agent API key (ADR-0058). A `--redact-env` value beyond a bound, which was matched raw before,
   now fails preflight. The check of a stored graph for `--redact-env` values still compares raw bytes.
6. The workspace scan also searches the paths of changed files that still exist, for the raw granted values, as the
   content search does. A path that holds a value is never recorded: the finding, and any policy evidence made
   from it, carries the fixed text `(file name withheld)`. No event field or schema changes.

## Amendment 2026-12-27: `paths.write` of an Agent at integration and in audit (F3.9a T7)

Items 3 and 4 were accepted by the owner on 2026-12-27. Items 1, 2 and 5 are implemented as recommended; owners may
object in review (PR #494).

**Why.** Decision 8 says that an Agent's `paths.write` is `contained` by the integration refusal of F3.1. It does not
say what counts as the node's change, when the check runs, or what happens to a node that was already accepted.

**Change.** Items 1 to 3 and 5 apply in enforce mode to an Agent node with `paths.write` and `isolation: worktree`;
item 4 applies in audit mode.

1. **A merge that would leave the patterns (decision 1).** `Integrate` compares the unit with the run's base commit,
   and the merged tree with the previous tip. If only the merged tree has a change outside `paths.write`, because
   another unit renamed a path, the unit is refused as `policy_blocked` although Git merges it cleanly. The failure
   text names the merge. It is not reported as a merge conflict (ADR-0024).
2. **A timed-out attempt (decision 2).** An attempt that timed out or failed is checked too. If it left a change
   outside `paths.write`, the node ends `policy_blocked` and the remaining attempts are not used. This is the rule
   that a policy block is never retried (decision 9), applied to a timeout that would otherwise be retried.
3. **Files the Gate writes (decision 3).** The check runs after each attempt, again after every verdict of the
   loop's Gate, red included, and after a red baseline check. It looks at the worktree, not at who wrote to it, so a
   file written by the Gate's process counts as the node's change: Git must ignore it or `paths.write` must cover it.
   Otherwise the node ends `policy_blocked`. For these nodes this replaces the "Not covered" sentence of the
   amendment 2026-12-26 on the `test_command` Gate, as far as it names `paths.write` of the Gate's process. The rest
   of that sentence stays: `network` of the Gate's process and what it starts itself are not covered. The Gate's
   process is not confined; its files are only kept out of the integration.
   *Changed by F3.9f (ADR-0068): with `confinement: required` the Gate's process is confined on Linux.*
4. **The audit record (decision 4).** In audit mode an Agent's changes outside `paths.write` are one `recorded`
   `policy_violation` (`paths_write`, `out_of_scope_write`), in a shared workspace and in a worktree. They are read
   from the F3.8 scan window of the node run, the source of the Shell check of T6b. This differs from the option
   chosen on #448 (decision 4 = A), which says "reusing the F1.8 changed-files result". Reason: that result exists
   only for a node with a `changed_files_scope` Gate, and it is judged against the `allowed_paths` of that Gate, so an
   Agent with `paths.write` and no such Gate would record nothing. The window makes the same kind of Git comparison
   for every such node. Its cost is the attribution rule of T6b: in a shared workspace a neighbour's concurrent
   change is recorded for this node too. A window that cannot be read is recorded as `scan_unobserved` (ADR-0086).
5. **Withdrawal after acceptance.** The check inside `Integrate` runs after the attempt was accepted. If it refuses,
   the node ends `policy_blocked` and its accepted outputs are withdrawn: the run result does not hold them and no
   downstream node receives them. The integration ref does not move, the unit ref keeps the refused content, and
   accepted siblings are untouched. The events recorded before stay, because the log is append-only:
   `attempt_finished` with outcome `accepted` and, for a unit, a green `return_envelope`. A reader must take the
   node's outcome from `policy_violation` and `node_finished`. So the `execution_error` close of a blocked attempt
   (amendment 2026-12-22, item 2) does not hold for this case; it does hold for a block found before acceptance.

**Consequences.**

- A graph whose Gate writes reports or caches that Git does not ignore ends `policy_blocked` in enforce mode until the
  files are ignored or listed in `paths.write`.
- A node can be refused for a rename that another unit made.
- No event type, field, value or schema version changes, and neither does the graph schema.
- If the owner decides otherwise on an item, the code and this amendment change together.

## Amendment 2026-12-31: secrets on Windows (#723, accepted)

Status: **accepted (owner, 2027-01-01, #723 D1 = A)**. Steps W-S1, W-S2 (see "Results of W-S1 and W-S2"), W-S3 and W-S4
are done; W-S5 is not. With it the owner accepted:

- secrets are handed over and masked, files are not searched, and enforce refuses the whole run (S2, S5);
- no surface shows a green tick when the search was not done or was done only in part, on every system (S5);
- a new history folder is readable only by the user, the system and administrators; existing ones stay as they are (S7);
- UTF-16 output is masked too, before masking on Windows is called complete (S4, step W-S5).

**Rule.** On Windows a Shell node gets its secrets and recorded output is masked, as on Linux and macOS. The search of
changed files is not done there: it is reported as not done, never as clean, and enforce mode refuses the whole run before
a secret is read.

Statements about Windows are marked **[code]**, **[test]** (ran on a Windows runner), **[doc]** (a Microsoft page, listed
under "Sources") or **[assumed]** with the test that must confirm it. Nothing was run on Windows for this amendment.

### S1. What already works, and its evidence

The F3.8 spec said that no F3.8 test had run on Windows. That is out of date:

- **Every pull request that touches these packages** runs `internal/shell` and `internal/agent/cliproc` completely on
  Windows (workflow "Windows process timeouts", job `process-race`). In run 53009662437 (2026-12-31) these passed:
  `TestRunDeliversSecretEnvToChild`, `TestRunSecretEnvCoexistsWithAttemptVariable`,
  `TestRunSecretEnvDoesNotLeakIntoFailure`, `TestExecuteRefusesSecretEnvWithoutGrantAndNeverStartsTheProcess`,
  `TestShellConfigRejectsInvalidSecretEnv` and `TestEnvironmentHoldsRefsThenSecrets`. The job does not require them by
  name.
- **Once, by hand:** run 51597570705 of `ci-other-os` (2026-12-24, commit 5c227dae). The packages
  `internal/domain/secrets`, `internal/adapter/envsecrets`, `internal/adapter/secretscan`, `internal/adapter/yamlgraph`,
  `internal/app/permissions` and `internal/gitstate` passed. `internal/runtime` failed, but none of its secret and
  redaction tests was among the failures. This log names only failed tests, so it does not prove that a single test ran.
- **Not proven natively:** the forms added after that run (JSON escaping, line endings, single lines, surrounding white
  space); a complete `run` or `serve` with a secret, because those tests use `/bin/sh` and skip; the refusal in enforce
  mode with the real probe.

### S2. Scope

| Part | On Windows |
| --- | --- |
| `env` provider, preflight, ambient-bypass rule, graph and `--input` guard | supported |
| Delivery to a Shell node | supported |
| Delivery to an Agent node | not offered: Agent nodes are refused there (ADR-0060) |
| Masking of events, results, CLI output, API responses, export and kept Shell logs | supported, for the listed forms (S4) |
| Search of changed files, audit mode | not done; recorded as unobserved (S5) |
| Search of changed files, enforce mode | the whole run is refused in preflight |

### S3. Environment variables

- **Names have no case.** Every check of a name against another one ignores case on every system: a duplicate, a
  collision with `env`, `env_allowlist` or `input_env`, the reserved name and the ambient-bypass rule **[code]**
  (`secret_env.go`, `bypass.go`, `ref.go`), **[test]** `TestShellConfigRejectsInvalidSecretEnv`. A graph is therefore
  accepted or refused the same way everywhere.
- **Reading.** The provider asks Windows for the name as the graph writes it. That Windows finds `GH_TOKEN` for
  `env/gh_token` is **[assumed]** `TestWindowsProviderFindsAVariableInAnyCase`.
- **The child gets a list, not the runner's environment.** It holds the allowed variables, `env`, inputs and the node's
  own secrets **[code]**. Go adds `SYSTEMROOT` when it is missing and keeps one entry per name, ignoring case **[code]**
  (`os/exec`). A node without the grant does not get the value: **[assumed]** for a complete run,
  `TestWindowsOnlyTheAssignedStepGetsItsSecret`.
- **Children of the child** inherit its environment by default **[doc 1]**. They belong to the granted node, as on Linux.
- **Size.** A variable can hold 32,767 characters **[doc 1]**, more than the 16 KiB that a secret may have. A larger value
  fails preflight.
- **A value that is not valid Unicode** is not valid UTF-8 for Tarmind and is refused where output is rewritten as JSON
  (`secret_invalid_value`), as on Linux **[code]**.

### S4. Output: encodings and line endings

- The masked forms are those of decision 4 and its amendments, on every system. They are byte forms of the UTF-8 value
  **[code]** (`forms.go`).
- **Line endings.** A value of several lines is masked with LF, with CRLF and line by line **[code]**.
  **[assumed]** on Windows: `TestResolvedMultiLineSecretIsMaskedInCommonRenderings`, required by name there.
- **What the Windows shells print.** For an ASCII value, `cmd.exe` and Windows PowerShell 5.1 write to a pipe the same
  bytes as UTF-8. **[assumed]** `TestWindowsMasksWhatCmdAndPowerShellPrint`, which runs both with the console code page
  of the runner and searches the store, the CLI output and the export for every form.
- **UTF-16 is not masked yet.** No listed form is a UTF-16 form **[code]** (`forms.go`), on any system. A program that prints
  UTF-16, which is more common on Windows, puts the secret into the recorded output unmasked. The owner decided that
  UTF-16 output is masked too (step W-S5). The F3.8 spec and `docs/security-model.md` state the gap until then, and F3.8
  does not call masking on Windows complete before.
- **The list is the promise.** The documentation says which forms are masked and promises nothing else. No text encoding
  beyond UTF-8 and UTF-16 is decided.
- **Diffs.** `--record-diffs` records no patch for a file that is not valid UTF-8 **[code]**.

### S5. What a person is told about the search

- **Enforce.** Preflight refuses the whole run when a node holds a secret, with `policy_unenforceable` at its
  `secret_env` and `secret_policy_denied`. Nothing starts and no secret is read **[code]**: the probe reports no Git
  evidence on Windows (`hostprobe`). **[assumed]** with the real probe: `TestWindowsEnforceRefusesAStepWithASecret`. If
  a window is unreadable later, ADR-0086 blocks the node.
- **Audit.** The node runs. Its `secret_in_workspace` check has the reason `secret_scan_unobserved`, also when nothing
  changed, and a `scan_unobserved` violation is recorded **[code]**. **[assumed]** natively:
  `TestWindowsAuditRecordsThatTheSearchWasNotDone`.
- **Words.** The check keeps its verdict `green` in the event, because only a finding is red and no schema changes. No
  surface may show that verdict alone. For `secret_scan_unobserved` it says "not searched for secrets", and for
  `secret_scan_incomplete` "searched in part", without a success mark: the CLI, `runs show`, the desktop, and the export
  through its reason. This holds on every system. Done (W-S3).
  *Exception (accepted, owner, 2027-01-02):* the CSV row of a failed step keeps its failure kind in
  `reason_code` and shows plain `green` for such a search. The JSON export has both facts.
- **Before the run.** For a node that holds a secret where nothing can be searched, the permissions report gives the
  warning `secret_search_unobserved`. A person reads it before the run starts, also in the desktop. Done (W-S3), in
  both policy modes.
- A resume that is offered on Windows later follows the same rules.

### S6. What a search on Windows must keep, if it is built

Option B of #723 is not chosen. If it is taken up later, it needs its own decision and at least these rules. Until all of
them hold, the search stays unobserved.

- **Files.** A file is opened without following a reparse point, and is the file that was looked at before. A junction,
  in the path or as the entry, is not entered: the entry is a gap. `TestWindowsSearchDoesNotEnterAJunction`,
  `TestWindowsSearchRefusesAReplacedFile`.
- **Names.** A name that Windows rewrites makes the whole observation fail **[test]**
  `TestChangedFailsForNamesWindowsRewrites`. A finding names the path as Git lists it, whatever the case or short form.
- **Named streams** are content **[doc 2]**. Each is searched, or its file is a gap.
  `TestWindowsSearchCoversNamedStreams`.
- **A file that another program holds** can refuse to be opened **[doc 3]**. It is tried again for a bounded time and is
  then a gap, `unreadable`. `TestWindowsSearchReportsALockedFile`.
- **Long paths** beyond 260 characters are searched or are a gap. `TestWindowsSearchReadsLongPaths`.
- **Value.** It is sought with LF and with CRLF, and in every text encoding that S4 masks by then.
- **A gap is never clean.** One `unreadable` or `not_regular_file` gap blocks the node in enforce mode; a bound that was
  reached gives `secret_scan_incomplete`. `TestWindowsEnforceBlocksASearchWithAGap`.

### S7. Access rights of the run store

- No listed form of a secret is written to the store. That does not depend on access rights.
- The modes 0700 and 0600 are Unix modes. On Windows, Go creates a directory without a security descriptor **[code]**, and
  it then inherits the access list of its parent **[doc 4]**. The desktop keeps its store in the user's application data
  folder **[code]**. With `--store-dir`, the person chooses the folder, and the documentation says to choose a private one.
- Done (W-S4): a store directory that Tarmind creates on Windows gets the access list of a worktree root, the current
  user, SYSTEM and Administrators only, and the current user as owner **[code]** (`internal/privatedir`, shared with the
  worktree root, **[test]** `TestNewManagerCreatesAPrivateWindowsRoot`). It is created with that list, so it is never
  open in between, and what is created in it inherits the list. Missing parents are ordinary folders that inherit from
  theirs. An existing directory is not changed, also when the path leads through a link, or when another process creates
  it meanwhile **[code]**. Proven on a Windows runner (`windows-store.yml`,
  run 53283906109, 2027-01-02): `TestWindowsNewStoreIsPrivate`,
  `TestWindowsExistingStoreKeepsItsAccessList`.
- **Only where the volume keeps access rights**, such as NTFS and ReFS. FAT32 and exFAT have none: a new store there is open
  to everyone who can use the drive, and Tarmind does not say so. **[assumed]**, no test.
- **Network share.** A file server that does not know the local account can refuse it as owner **[assumed]**, no test.
  Creating the store then fails; it is never created open instead. The way out, which the error names **[code]**
  (`TestWindowsARefusedOwnerSaysWhatToDo`), is to create the folder yourself first: an existing one is left alone.

### Alternatives considered

- **B of #723: search on Windows too.** Enforce mode could then admit a secret there. It needs a new file reader and every
  rule of S6, and is more than Phase 3 asks for.
- **C of #723: no secrets on Windows.** Nothing to prove. A person would then pass tokens through `env_allowlist`, where
  they are masked only if `--redact-env` names them too.
- **Allow enforce with a warning.** Contradicts decision 7 and ADR-0086.
- **A new verdict beside green and red.** Clearer in the event. It changes the event contract for every reader, and the
  reason already says it.

### Plan

| Step | Change | Depends on |
| --- | --- | --- |
| W-S1 (done) | Native tests of delivery and masking, and the required list of a Windows workflow | - |
| W-S2 (done) | Native tests of the enforce refusal and of the audit record | - |
| W-S3 (done) | The words of S5 in the CLI, the desktop and the permissions report | - |
| W-S4 (done) | A private store directory on Windows | - |
| W-S5 | Mask UTF-16 output, on every system | W-S1 |

Tests that must pass on a Windows runner, where a skip counts as a failure:

- W-S1: `TestWindowsProviderFindsAVariableInAnyCase`, `TestWindowsOnlyTheAssignedStepGetsItsSecret`,
  `TestWindowsMasksWhatCmdAndPowerShellPrint`, `TestWindowsServeReturnsNoFormOfASecret`,
  `TestWindowsKeptShellLogsHoldNoFormOfASecret`, and by name the existing `TestRunDeliversSecretEnvToChild`,
  `TestFormsMatchIndependentOracle`, `TestFormsOfAMultiLineValue`, `TestResolvedSecretSplitAcrossWrites`,
  `TestRedactionBase64AllAlignments` and `TestResolvedMultiLineSecretIsMaskedInCommonRenderings`.
- W-S2: `TestWindowsEnforceRefusesAStepWithASecret`, `TestWindowsAuditRecordsThatTheSearchWasNotDone`, and by name
  `TestScanReportsOtherOSAsUnobservable` and `TestAdmitRefusesASecretWhoseWorkspaceCannotBeScanned`.
- W-S4: `TestWindowsNewStoreIsPrivate`, `TestWindowsExistingStoreKeepsItsAccessList`.
- W-S5: `TestUTF16OutputIsMasked`, which also runs on Linux and macOS.

W-S3 is the same on every system: `TestASearchThatWasNotDoneIsNotShownAsPassed` and
`TestPermissionsWarnWhereASecretCannotBeSearchedFor` (`cmd/tarmind`), and vitest cases for both reasons in the desktop.

### Results of W-S1 and W-S2

Run 53281659862 of the workflow "Windows secrets" (2027-01-02) passed every test named for these two steps, so the
statements marked **[assumed]** in S3, S4 and S5 with one of those tests are now **[test]**. No product code changed.

### Sources

Microsoft Learn, read on 2026-12-31: 1. "Environment Variables" (Win32). 2. "File Streams (Local File
Systems)". 3. "CreateFileW function (fileapi.h)". 4. "CreateDirectoryW function (fileapi.h)", `lpSecurityAttributes`.

## Amendment 2026-12-31: what F3.9-AC1 asks of an Agent node (proposed)

The owner chose option A on #730. The text below is proposed.

**Why.** F3.9-AC1 said "A node cannot write outside allowed paths in enforce mode". For a Shell node on Linux the
kernel holds that (ADR-0094). For an Agent node decision 8 gives containment, not prevention, so the sentence could not
be met as written and did not say what an Agent node owes.

**Change.** In enforce mode F3.9-AC1 asks:

1. of a Shell node with `paths.write`: the write itself is refused, or the run does not start;
2. of an Agent node with `paths.write`: a change in its own worktree outside `paths.write` is never integrated. Such a
   node needs `isolation: worktree`, or the run does not start.

**What this does not promise.** A worktree is not a sandbox. The agent CLI runs with the user's rights. A write outside the
node's own worktree is not blocked. What one Agent writes into another node's worktree is judged by that node's
`paths.write`, and is integrated if it allows it or the node has none. A process can also write the repository's Git
metadata by absolute path, refs and the run's integration ref included: the Git guard (ADR-0051) watches
configuration, hooks and redirects, not refs or objects. The next integration refuses a moved integration ref; after
the last one nothing looks. The `test_command` Gate of an Agent node is not held to `paths.write`; what it writes
outside the worktree is not seen. A resume that turns enforce mode on keeps the units an earlier audit run integrated. Files that Git ignores are not checked in
enforce mode; they are not integrated either. The permissions report keeps the state `contained` and never says
`prevented` for an Agent node.

Blocking the write itself is the separate later entry F3.9g. Pinning the network of the Codex sandbox stays F3.9b T10.

**Consequences.** Only the wording of the criterion changes. No code, event, graph or report changes.

## Amendment 2026-12-31: a resumed run searches what an interrupted node run left (#722, accepted 2027-01-01)

Status: **accepted** on 2027-01-01 by the owner (#722). D1 = A: a resume searches before the retry, ignored files
included. Also decided: a file over a bound does not block and the search is reported as incomplete; every retried node
that holds the value is blamed; the commit each node started from is not recorded now; in enforce mode a hit, or a
workspace that cannot be searched, refuses the resume before anything is written.

**Why.** The scan window of a node run sees what changes after it opens. A node run that was interrupted has no
result, and the window of its retry opens over the files it left. In enforce mode a resumed run therefore did not
block a secret that only the interrupted node run wrote (F3.8 requirement 24).

**Change.**

1. **When.** A resume that runs nodes searches as its last check, before `run_resumed` and any other write, for each
   retried node that holds a secret and has no `isolation: worktree`, the values that node holds. The run limit does
   not count this search, because the run has not gone on yet; a cancelled search ends the command like any
   cancelled check and writes nothing. Secrets are resolved where preflight resolves them today. A resume that only finishes the run starts no node, reads no secret
   and searches nothing; this also covers an interrupted node that is not run again.
2. **What is searched.** In the Git work tree of the node: every file of the work tree that differs from the commit the
   run started from (in the index or in the work tree) and every untracked file, ignored files included, because a
   written token often lands in an ignored `.env`. The commit is `repo_commit` of `run_started`; it is that of the
   repository of the graph file, so it serves a node whose work tree is that repository (`repo_id`). Otherwise the
   files are compared with `HEAD`. File names are searched as in item 6 of the amendment 2026-12-26. A file Git cannot
   compare is searched, and so is a tracked file that Git would store unchanged although its own bytes hold other text
   (`ident` drops what stands in `$Id: ... $`; `working-tree-encoding` converts the file); CRLF line endings and the
   blob ID of a checkout do not count as other text. The bounds of requirement 13 on files and bytes (256 files, 8 MiB a file, 32 MiB) apply once
   to the files that are not ignored and once to the ignored ones, so that ignored files never use up the bounds of
   the others. Within each group the most recently modified files are read first, files of one time in path order. A
   scan after a node spends its bounds only on what that node changed; here every such file is a candidate, so a
   project with many of them exceeds the bounds more easily. The modification time only sets the order: a program can
   set it, and a moved or copied file can keep an old one, so a search over a bound stays incomplete. Each node has the
   30 s of one scan, and in enforce mode another 30 s to open its window (item 8).
3. **Incomplete.** The search covers the files of the work tree. It is reported as incomplete
   (`secret_scan_incomplete`) when the start commit is unknown for this repository (`run_start_commit_unknown`), when
   `HEAD` is not that commit (`commits_since_run_start_not_searched`), or when the index holds content that neither
   that commit nor the file holds (`staged_content_not_searched`), and also when Git warns about something other than
   a folder while it lists the files (`git_warned_while_listing`).
4. **A file with the value.** Enforce mode refuses the resume with `E_RESUME_SECRET_SEARCH`, like every other typed
   refusal: no event is written, the log stays as it is, the run stays `interrupted` and its accepted work is kept. The
   refusal names every such node and, per node, at most 64 files relative to the workspace (`paths`; the text quotes 20 and
   counts the rest). Names pass the redactor of the run, and a name that holds the value is withheld. It never shows the
   value and says to remove it and resume again. The command (exit 4), `POST /runs/{id}/resume` (409) and the desktop
   show it. Audit mode runs the node and records the finding
   in the one `secret_in_workspace` Check Result of that node run, together with what its own window finds, and as a
   `recorded` violation; a window of the node that gives no evidence is recorded beside it (`scan_unobserved`).
5. **Attribution.** Every retried node whose own secret is found is blamed, as in item 3 of the amendment 2026-12-22.
   The finding says that the workspace holds the value, not who wrote it: the file can come from the interrupted node
   run, from another node, from a person, or from before the run.
6. **No evidence.** As ADR-0086: when Git or the scanner gives no evidence (no work tree root, a commit that is
   missing, a listing that fails or is too long, the time bound), or a file cannot be read or is not a regular file,
   or Git says that it cannot open a folder while it lists the files, or the node's own window cannot be opened, and no
   finding exists, enforce mode refuses the resume as in item 4 (`scan_unobserved`) and audit mode records it. A file or byte over a bound of item 2 is not a lack of evidence: the check says
   `secret_scan_incomplete` and the node runs.
7. **A changed value.** Only the values this process resolves are searched. A secret that is gone refuses the resume
   at preflight. A value that was changed since the first process cannot be searched for by its old value: nothing is
   stored about values, and the warning `secrets_not_compared` says so.
8. **A file that appears after the search.** In enforce mode the window of the node opens before the search and stays
   open until the node ends. After `run_resumed` and before the first node starts, inside the run limit, the files that
   changed since are read through it; the work tree is not searched again. A file with the value, or no evidence, then
   blocks the node before its command starts: the red `secret_in_workspace` Check Result, `policy_violation`
   (`secrets`, `secret_in_workspace` or `scan_unobserved`, `blocked`), the red `execution_policy` Check Result and
   failure kind `policy_blocked`. That ends the run, and its message says so. A file that appears still later is
   found when the node ends, as for every node. Audit mode has no second look.

No new event type, field or schema; the reasons of item 3 are reference texts of the incomplete check. An
isolated node gets a fresh worktree and is not searched. A run with no secret on a retried node does no extra work.

**Trade-offs.**

- A file that held the value before the run, for example a project `.env`, or that a person wrote between the two
  processes, refuses the resume in enforce mode. The way on is to remove the value from the named files and resume again.
- While `serve` searches, the request waits for its answer and the run cannot be cancelled through the API yet.
- A block of item 8 is recorded on the new node run. In audit mode a cancelled node run records neither
  this search nor its window.
- A repository with more ignored files than the bounds, or a graph file outside the repository of the node, gives
  `secret_scan_incomplete` on a retried node.
- The log does not record, per node, the commit the workspace held before it started (decided 2027-01-01: not now). It
  would give the search a start commit for the work tree of every node, and it would change the event contract.
