# CLI behaviour

The command list is in the [README](../README.md#command-reference); `tarmind help [COMMAND]` prints the
flags of one command. This page records how the commands behave. Paths in commands are relative to the
repository root.

## Running graphs

`tarmind help [COMMAND]`, or `-h` or `--help` after any command, prints the commands or the flags of one
command on stdout and exits 0. `tarmind --version` is the same as `tarmind version`: the first
line is the bare version, and a stamped build adds `commit: ` and `date: ` lines
([release.md](release.md#what-can-be-done-today)). A command line that cannot be read exits 2 with a message on stderr that ends with the `--help` command to run.

`serve --<id>-bin ABSOLUTE_PATH` registers that adapter for Agent nodes in graphs started through the
API (ADR-0060); `tarmind adapters --json` lists the adapter table as names only.

`runs resume` continues an interrupted run started with `--resumable` under the same run ID (F3.3; Linux and macOS,
not offered on Windows yet). The desktop app resumes such a run too (F3.3a): one started with its "Make runs
resumable" setting.

- **What runs again.** Nodes recorded as succeeded are not run again. Results are recorded when all nodes running
  together have ended, so a node that finished beside one still running counts as started without a recorded end.
- **Uncertain nodes.** A node that started without a recorded end may have had side effects and runs again only with
  `--retry NODE`; without it the command refuses and lists the flags to repeat. A retry is also refused while files
  that the interrupted node changed outside its allowed paths still differ. A node that the execution policy had
  blocked in enforce mode is never run again (`E_RESUME_POLICY_BLOCKED`): start a new run.
- **Views.** A run of a graph with `workspace_view: integrated` cannot be resumed (`E_RESUME_WORKSPACE_VIEW`).
- **Adapters.** A resume starts only the adapter binaries its own flags name: give `--<id>-bin ABSOLUTE_PATH` (and
  `--opencode-model`) again for each adapter that a remaining Agent node uses; another path than the first one is
  announced.
- **Store.** A run whose store lies in the workspace of an Agent node without `isolation: worktree` is refused, and
  the decisions it takes over from the log are named.
- **Settings.** It takes the other launch settings of the first process (workspace directory, `--redact-env` names,
  whose variables must be set again unless the resume only finishes the run, limits and policy mode), re-reads the
  graph file and refuses when it changed.
- **Outputs without a value.** When a graph output reads a succeeded node whose value was not stored, the resume
  starts no node and ends the run `failed` (`graph_output`); the warning `graph_output_unrecorded` names the output.
- **Refusals** leave the event log unchanged. Exit codes are those of `run`, plus 4 for a refusal.
- **Human nodes.** A node that waited keeps its request: decide it with `--approve NODE` / `--reject NODE` or at the
  prompt on a terminal. The flags also decide, in advance, a human node that has yet to ask, or one named in
  `--retry`; without a terminal every human node that the resume asks needs one.
- **Worktrees.** A run with `isolation: worktree` nodes keeps the base commit of its first process: the integration
  ref is moved back to the last kept unit, and the worktree of a retried node is removed only when it is provably the
  run's own.
- **Changed secrets.** A secret that was changed since the first process is not noticed: its old value can reach the
  log and the command's output.

`POST /runs/{id}/resume` of the loopback API is the same resume (`{"approve":[],"reject":[],"retry":[]}`; `202` with the
run ID and warnings, `409` with the `E_RESUME_*` code otherwise). `serve` resumes only a run whose recorded workspace is
the directory it works in, runs Agent nodes only with the adapters it was started with (same binary and option) in
registered repositories, and never widens its own policy mode, concurrency or redactions. A run recorded as `audit`
and resumed once by an enforcing `serve` has `enforce` in its log: unless the graph enforces, `runs resume` refuses it
afterwards and only this route resumes it, in enforce mode. A human node that the body
does not decide waits for `POST /runs/{id}/decisions/{nodeRun}`.

`runs orphans` reports the processes a stored run may have left behind after its runner died
(ADR-0083). Without `--terminate` it only reports: it signals nothing and changes no file. Every stored run (`run
--store-dir` and `serve`) records the processes of its Shell nodes, agent CLIs and command Gates, and the Git commands
of worktree isolation that change something (`git node "a"` in the report).
The record does not hold read-only Git, the Git commands of `--record-diffs`, or a descendant that left its process
group, and there is none without a store or on Windows, so an empty report does not prove that nothing of a run is
still running. A run stored by an earlier version reads "no process record".

`runs orphans RUN_ID --terminate` stops the `confirmed` process groups of one run whose runner is gone: SIGTERM,
`--cancel-grace` (default 5s), SIGKILL (Linux and macOS). It refuses with `run_locked` while the run is in use and with
`runner_alive` while a runner of it exists. Before every signal it proves the group again; without proof it sends
nothing more and reports `leader_gone`. A group whose leader is already gone is only reported. It appends what it did to
`processes.jsonl`; the event log is not changed and the run stays `interrupted`. Exit codes: 0 when every confirmed
group is empty (also with nothing to do), 1 when one is not or the command refuses, 2 usage, 4 unknown run, 130
interrupted. Exit 0 speaks only of `confirmed` groups: entries that cannot be verified are listed and may still run.
As for a run, a first Ctrl+C starts no further group and leaves the current one its full grace; a second one skips
the rest of the grace. Known limit: a child that the recorded leader starts from its own SIGTERM handler right before
it exits may not be seen; it is then reported `leader_gone` and keeps running, although SIGTERM was already sent. On Windows there is nothing to terminate: the Job Object ends the children with the runner.

A Git command of worktree isolation that is stopped can leave a worktree behind; one ended by SIGKILL can also leave it
locked (`locked initializing` in `git worktree list`), which `git worktree prune` skips and `remove --force` refuses.
Check with `mount` that nothing is mounted inside it, because a forced removal can delete the files behind a mount,
then run `git worktree remove -f -f <path>`.

The graph path is relative to the current process directory. Shell node
`cwd` and relative executable paths retain the same process-directory
semantics; they are not resolved relative to the graph file. The CLI does not
change the working directory. The default concurrency limit is 2.

Repeat `--input` for distinct graph input names. The first `=` separates the
name from the value, so `--input message=a=b` supplies `a=b`. Duplicate names
are usage errors. Values use the declared graph type: strings stay literal,
numbers use JSON number syntax, booleans require `true` or `false`, JSON must
be one valid JSON value, and artifact references are nonempty opaque strings.
Unknown and missing required names are graph input errors. Inputs are bound to
node ports. Shell nodes can expose selected string inputs to the child through
an explicit `input_env` mapping; values are never interpolated into argv.

```bash
tarmind run .agents/graphs/phase0-cli.yaml --input message=hello --json
```

The `.agents/graphs/phase0-cli.yaml` example has three Shell nodes, two independent branches,
explicit graph and edge bindings, and a deterministic final graph output. Its
Shell nodes map selected string inputs to child environment variables with
`input_env`; the dependent output includes both branch values. The example
uses `go run` for a portable helper process, so run it from the repository
root with the Go toolchain installed: the version on the `go` line of `go.mod`
or newer, because these examples set `GOTOOLCHAIN=local` and an older `go`
does not download another toolchain for them. Other graphs may use any
available executable and do not require Go at execution time.

Human status and diagnostics go to stderr. Node stdout goes to stdout and
node stderr goes to stderr, each labeled with node ID and stream. Default mode
renders retained events after completion; `--watch` renders a live sequence
prefix immediately and replays its retained tail after completion. Labels are presentation and do not preserve the exact
original byte stream. `--watch` displays partial log chunks immediately and
cannot be combined with `--json`.

On a terminal, control characters in the output are shown as escapes such as
`\x1b` or `\r` instead of being obeyed, so colours from a node do not show
either. Line breaks and tabs are kept. Redirect to a pipe or a file to get the
text unchanged; `--json` is never changed.

`--json` writes one JSON document to stdout, without human progress text. The
versioned envelope has `cli_schema_version: 1`, `command`, `status`,
`diagnostics`, `failure`, and `error`. A started run also has `graph_id`,
`graph_version`, `run_id`, `nodes`, `outputs`, and `events`. Graph output values
carry `name`, `type`, and a JSON value of that type. Events use event schema 29 (older schema records remain readable), including base64-encoded log bytes and authoritative per-run sequence
numbers. An `attempt_finished` event carries `duration_ms`, the attempt's own time without the wait for its batch
(ADR-0093). A preflight failure has no run ID or events. A started run includes
`nodes` and `outputs` arrays even when empty. The CLI does not automatically
discover secrets in child output. Repeat `--redact-env NAME` to redact the
current value of each named environment variable from event logs, normalized
progress string fields, evidence and their human display, without putting the value in CLI arguments. The variable
must be set. From 8 bytes up, the value is also redacted in its hex, percent-encoded, Base64, JSON-escaped,
line-ending and per-line forms; a value over 16 KiB or with too many lines stops the run before it starts.
The same set also masks the printed run result: string and artifact reference
outputs and failure messages carry the marker, and number, boolean or JSON outputs
that redaction would change are withheld (`value: null`, declared `type` kept).
Both carry `redacted: true`, which is absent when nothing was redacted. Values
passed to downstream nodes are not altered.

A graph can declare secrets by reference (`secrets: {gh_token: {secret_ref: env/GITHUB_TOKEN}}`) and assign them
to a Shell node with `config.secret_env: {GH_TOKEN: gh_token}`. The runner reads the variable once before the run
starts, fails the run before any event when it is unset or empty, passes the value only to the assigned node's
environment, and redacts it (and its hex, percent-encoded, Base64, JSON-escaped, line-ending and per-line forms) from events and output. A scan of the
changed files of a granted node records whether the value was written into their names or content; it only reports. This
is not a sandbox: the granted process can read, transform or send its own secret, and redaction does not catch
every transformation. An Agent node can be granted the login key of its own program: see
[Give an agent its key](#give-an-agent-its-key).

`--record-values` (off by default, on `run` and `serve`) adds one
`value_recorded` event per supplied graph input and per accepted output port
(ADR-0023, `docs/features/F2.3-E6-recorded-run-values.md`). Values are
redacted with the `--redact-env` list before they are cut to 16 KiB per event
and 1 MiB per run; `truncated` marks a cut or omitted value. Redaction covers
only configured secrets, so recorded values can contain other sensitive data
and are stored with the run when a store is used. `serve --redact-env` has the
same meaning as on `run` and also refuses to store a graph that contains a
configured secret.

`--keep-shell-logs` (off by default, on `run` and `serve`; `run` needs
`--store-dir`, otherwise a usage error, exit 2) keeps the complete stdout and stderr of every Shell attempt as a
file `<store>/<run_id>/artifacts/<sha256>` (0600, in a 0700 directory) and
announces it with an `artifact_recorded` event that holds metadata only
(ADR-0074, `docs/features/F3.5-artifact-store-local.md`). The file holds the same
redacted bytes as the `log_chunk` events: only `--redact-env` and
secret-reference values are masked. Each artifact keeps at most 64 MiB and a run
at most 256 MiB; a cut is recorded as `truncated` with `omitted_bytes`. A failed
write never changes the node's result: it is recorded as `failure: write_failed`
and warned about on stderr. Artifacts are removed with their run by `runs prune`.

`--keep-check-output` (off by default, on `run` and `serve`; `run` needs
`--store-dir`, otherwise a usage error, exit 2) keeps the complete stdout and
stderr of every `test_command` check of a loop attempt or baseline as
`test_output` artifacts, stored, redacted and limited like Shell logs, with one
per-run budget for both (ADR-0099, `docs/features/F3.5a-check-output-artifacts.md`).
The golden patch proof is not kept, and the `diff` command Gate produces none.
The verdict and its bounded evidence do not change. The desktop app has no switch
for it yet.

`--resumable` (off by default, on `run` and `serve`; `run` needs `--store-dir`,
otherwise a usage error, exit 2) stores what a later resume of an interrupted run
needs (F3.3, ADR-0070); `runs resume` (above) continues it. A hangup interrupts
such a run instead of cancelling it (see [the signals below](#signals-and-a-closed-terminal)). The run directory
then also holds:

- `values/<sha256>.json` (0600): the graph inputs and every accepted output,
  complete and **not redacted**, so also `--redact-env` and secret-reference
  values that a node printed. `node_finished.value_ref` names the files by hash; a
  value never enters an event.
- `resume.json` (0600): the launch settings, with local paths and variable names
  and without secret values or credentials.

The store of such a run must lie outside the workspace of every Agent node without `isolation: worktree`: `run` and
`serve` refuse it otherwise (`store_in_workspace`), so pass `--store-dir` with a directory elsewhere. This does not
protect the store from Shell nodes, which run with your own rights.
Neither is exported, and `runs prune` removes both with their run. The option is
independent of `--record-values`. Such a run starts no node and no further attempt
once its event log cannot be written. `run` then exits 1 and the run ends failed
with `E_EVENT_LOG_LOST`, unless every node had already succeeded; `serve` cancels
the run, as it does for every run. If a value file cannot be
written, the node's result is unchanged and a warning on stderr says that a resume
may be refused, or may only end the run as failed.

If a human-output write fails, the CLI reports the error on stderr when
possible and exits 1, except that a run cancelled by a signal still exits 130.
A closed stdout or stderr pipe also returns exit 1;
`--watch` cancels an active run when rendering fails, unless the signal of a
closed terminal arrives within 250 ms (5 s once the terminal is known to be
gone). With unblocked output,
`--watch` presents retained lifecycle/evidence, including cancellation, through
replay without duplicates. Progress can be omitted: retained logs/progress are
bounded to 4 MiB encoded whole-event JSON / 4096 items; the live FIFO is bounded
to 1 MiB / 1024 items including its in-flight head. Retention drops new progress
when full; first live overflow seals admission so delivered events form a
sequence prefix. Sequence gaps are expected. A final `progress_omitted` marker
reports separate retained/live omitted events and encoded bytes. The marker and
`run_finished` are replay-only after the delivery pump stops and joins. Slow
readers cannot block the scheduler. A blocked CLI output pipe can still block
presentation. Lifecycle/evidence memory remains proportional to the graph and
evidence size; legacy Shell output capture is unchanged. These are progress
bounds, not a constant-total-memory guarantee.

If JSON cannot be written, the CLI reports the write error on stderr and
exits 1 (130 for a run cancelled by a signal); stdout may contain an incomplete
document in that case.

| Exit code | Meaning |
| --- | --- |
| 0 | Valid graph or successful run |
| 1 | Internal CLI, serialization, or output write error |
| 2 | Invalid command, flag, or `--input` syntax |
| 3 | Graph file, parse, validation, or input preflight error |
| 4 | Started graph run failed; also an unknown run ID, every `runs resume` refusal and an artifact `runs artifact` cannot read |
| 124 | The run deadline passed (`--run-timeout` or the graph's limit) |
| 130 | Run cancelled by Ctrl+C, SIGTERM or SIGHUP, or interrupted by a SIGHUP (`--resumable`) |

### Signals and a closed terminal

On Ctrl+C, SIGTERM or SIGHUP (a closed terminal, a lost SSH session), the CLI
cancels the run context and waits for the scheduler. Shell and Codex executors terminate the whole process tree on
cancellation (`internal/proctree`, ADR-0028; Unix, Windows is F3.4a). If a watch output pipe stops
reading, cancellation may omit late live presentation, while the retained
lifecycle/evidence remains complete and progress loss is explicit. A run
cancelled by a signal exits 130 even if its output can no longer be written.

A second Ctrl+C or SIGTERM skips the rest of `--cancel-grace`; a repeated
SIGHUP does not. A SIGHUP that was already ignored when the CLI started
(`nohup`) stays ignored. SIGQUIT (Ctrl+\\) is left to the Go runtime: it prints a
stack dump and exits without cancelling, so node processes can keep running
(`runs orphans` lists the recorded ones).

A hangup ends an ordinary run as `cancelled`. A run started with `--resumable`
(also by `serve --resumable`), or continued with `runs resume`, is only
interrupted (ADR-0091): its processes are stopped, the log gets
`run_interrupted` and no end, `--json` has status `interrupted`, the exit code
is 130 (0 for `serve`) and stderr names the `runs resume` command. Finished nodes
are kept; the stopped ones need `--retry`, and `--json` still shows them as
`running`, because no end was recorded. The first signal decides: Ctrl+C or
SIGTERM after the hangup only skips the grace, and a session manager that sends
SIGTERM first, as systemd does by default when it stops a unit, cancels the run.
To let a run go on through a disconnect, start it under `nohup` or `setsid` with
its output redirected to a file, or inside `tmux`; that keeps the hangup away,
not a SIGTERM.

## Other commands and flags

- `graph permissions PATH` reports what each node requests, what this machine can enforce and what a confined `test_command` is held to. It runs nothing from the graph.
- `graph import --from agentctl-v1 SOURCE [--output FILE]` translates an agentctl v1 file into a graph and runs
  nothing. It writes no graph and exits 3 when a construct is unsupported; `--allow-weaker` accepts the listed
  weakened guarantees, and `--workdir DIR` resolves relative `cwd` values. See
  [F0.1a](features/F0.1a-agentctl-graph-import.md).
- `--policy-mode audit|enforce` (`run`, `serve`; default `audit`) sets the runner's execution policy mode. A graph
  can raise it, never lower it. `audit` blocks nothing. The policy covers only graphs that declare a `policy` or a
  secret. In `enforce` a node with a secret needs a `cwd` at the root of a Git work tree with a commit, or
  `isolation: worktree`; otherwise, and always on Windows, the run is refused before it starts. On Windows `enforce`
  also refuses a run that declares `paths.write` or `network: off`; see [the security model](security-model.md). In
  `audit` a node with a secret runs. Where its files cannot be searched (neither of these, or Windows), the permissions
  report warns first (`secret_search_unobserved`) and its `secret_in_workspace` check says `not searched for secrets`.
  Elsewhere there is no such warning; the check says `searched in part` when a limit or an unreadable file left gaps,
  and `not searched for secrets` when the search itself fails. See [graph-spec](graph-spec.md).
- `--record-diffs` (`run`, `serve`; off by default) records bounded, redacted file diffs of each attempt of Agent
  loop nodes as `attempt_diff` events. See [F2.8](features/F2.8-attempt-compare.md).
- `--worktree-root ABSOLUTE_PATH` (`run`, `serve`) is where the worktrees of `isolation: worktree` nodes and
  the temporary ones of `golden_patch` are created; the default is under the user cache directory.
- `--retain-worktrees never|failed|always` (`run`, `serve`; default `failed`) says which worktrees stay after a
  node ends. `failed` removes those of accepted and integrated units. A run always keeps its Git refs;
  `runs worktrees --remove` removes what is left later.
- `runs list` lists the stored runs, newest first. If a given `--store-dir` does not exist or is empty text, it warns on
  stderr (also with `--json`); the list is empty and the exit code stays 0.
- `runs show RUN_ID` prints the events of a stored run and, for a graph with Agent nodes, the usage each call
  reported: input tokens, output tokens and cost per call (an attempt, or one node run without a loop), with
  totals per node and for the run. The cost is what the provider's tool reported, not a bill. Unknown is never
  0, and a total that leaves out an unknown call is marked incomplete. When no call reported any, the text says so in
  one line; `--json` still lists the calls. Costs are added only within one node,
  for calls of one node run, one adapter and one currency; a run has no cost total. With `--json` the same is in
  `usage`: `graph_unreadable` (only when the graph cannot be read), `input_tokens` and `output_tokens` (`total`, absent when unknown, and `incomplete`) and `nodes`, each
  with `node_id`, the two totals, `cost` (`total`, `currency`, `not_added`, `incomplete`) and `calls`
  (`node_run_id`, `attempt_id`, `attempt`, `before_resume`, `input_tokens`, `output_tokens`, `provider_cost`,
  `currency`; an absent member is unknown). See [F3.10a](features/F3.10a-usage-tracking.md).
- `runs export RUN_ID --format json|csv [--output FILE]` writes a finished run without log bytes; a running run is
  refused. `serve` offers the same bytes at `GET /runs/{id}/export?format=json|csv`, and the desktop run inspector
  saves them with "Export…". See [F3.7](features/F3.7-export.md) and [F3.7c](features/F3.7c-run-export-api-and-desktop.md).
- `runs artifact RUN_ID ARTIFACT_ID --output FILE` writes one stored artifact, such as a log kept by
  `--keep-shell-logs`, to a file. `runs show` starts each artifact line with its ID. The size and the SHA-256 are
  checked first; a missing, changed or linked artifact exits 4 and writes nothing. A running run can be read. The
  content never goes to stdout or stderr, `FILE` cannot be inside the store, an existing file or link is replaced
  (but not one in or leading to `/dev` or `/proc`, such as `/dev/stdout`), and the new file has mode 0600 on Linux and macOS. Nothing is masked again: only `--redact-env` and
  secret-reference values were masked when the output was recorded, so read the file before you share it. See
  [F3.7b](features/F3.7b-artifact-content-export.md).
- `diagnostics` writes one JSON report to attach to an issue (F3.11, ADR-0076): the engine and Go version, OS, the
  capability report, the self-check result, the health of the run store and its last 20 runs (ID, status, timings, graph
  version hash, failure kind and reason). It is built from an allowlist: no repository or graph names, paths, file or
  log contents, values, diffs or environment names. Read it before you share it. Without `--output` it goes to stdout;
  `--output` creates a new file (owner-only on Linux and macOS) and never replaces one. With `--json` and no `--output`
  the report is in `diagnostics_bundle`. It changes nothing in the store, contacts nothing and exits 0 even when a check
  fails.
- `self-check` runs a built-in graph with a Shell node, a loop, a Gate and one retry, and stores nothing.
- `runs worktrees [--repo PATH]` (Linux and macOS) lists the worktrees and `refs/tarmind/` refs that isolated runs
  left in the repository of `--repo` (default: the current directory), each with a state and a reason. It only lists
  until you add `--remove`. It removes what belongs to a finished run of `--store-dir` and is held elsewhere:
  `--include-unintegrated` adds worktrees with changes or commits found nowhere else and refs whose commit no other
  ref contains, so read the list first. Interrupted and running runs, and what no run of the store proves to be
  Tarmind's, stay. Exit codes: 0, 1 when something could not be removed, 2 usage, 4 `--repo` is not a Git
  repository, 130 interrupted. Run it before `runs prune`: what a pruned run left is no longer proven and stays.
  States, reasons and the JSON form:
  [F3.1 worktree cleanup](features/F3.1-worktree-cleanup.md). A run of a graph with `workspace_view` cannot be
  resumed; if it stopped without an end, [remove what it left with Git](features/F3.1b-downstream-file-visibility.md#known-limitations).
- `runs prune [--dry-run]` removes finished runs beyond the store's retention. Retention is off until you add, by
  hand, `"retention": {"max_runs": 0, "max_age_days": 0, "max_total_bytes": 0}` to `store.json` in the store
  directory (0 means no limit). Unfinished runs are never removed, and Git worktrees and refs are not touched.

## Give an agent its key

The graph names the environment variable that holds the key; it never holds the key.
[`examples/agent-login-key.yaml`](examples/agent-login-key.yaml) is a complete graph:

```yaml
secrets:
  login: {secret_ref: env/TARMIND_AGENT_KEY} # a variable of the runner, under any name
nodes:
  edit:
    type: agent
    config:
      adapter: claude
      secret_env: {ANTHROPIC_API_KEY: login} # the variable the CLI reads
```

Set the variable in the environment that starts `tarmind` and run the graph as usual. In a terminal on Linux or
macOS, these two lines read the value without showing it or keeping it in the shell history:

```sh
read -rs TARMIND_AGENT_KEY
export TARMIND_AGENT_KEY
```

The key needs no `--redact-env`. Each adapter takes only its own login variable:

| `--adapter` | Variable in `secret_env` |
| --- | --- |
| `claude` | `ANTHROPIC_API_KEY` or `CLAUDE_CODE_OAUTH_TOKEN`, one of them |
| `cursor-agent` | `CURSOR_API_KEY` |
| `gemini` | `GEMINI_API_KEY` |
| `grok` | `XAI_API_KEY` |
| `copilot` | `COPILOT_GITHUB_TOKEN` or `GH_TOKEN`, one of them |
| `opencode` | the key variable of the provider of `--opencode-model`, below |
| `codex` | none; it uses its own sign-in |

Any other variable stops the run before a secret is read. The `opencode` variable is the provider name (the part of
the model before the first `/`) in upper case, `-` as `_`, plus `_API_KEY` (`openrouter/...` takes
`OPENROUTER_API_KEY`). The exceptions: `google` takes `GOOGLE_GENERATIVE_AI_API_KEY`; `alibaba` and `alibaba-cn`
`DASHSCOPE_API_KEY`; `amazon-bedrock` `AWS_BEARER_TOKEN_BEDROCK`; `cloudflare-ai-gateway` `CLOUDFLARE_API_TOKEN`;
`cloudflare-workers-ai` `CLOUDFLARE_API_KEY`; `fireworks-ai` `FIREWORKS_API_KEY`; `huggingface` `HF_TOKEN`;
`minimax-cn` and `minimax-coding-plan` `MINIMAX_API_KEY`; `moonshotai` and `moonshotai-cn` `MOONSHOT_API_KEY`;
`togetherai` `TOGETHER_API_KEY`; `vercel` `AI_GATEWAY_API_KEY`; `zai`, `zai-coding-plan`, `zhipuai` and
`zhipuai-coding-plan` `ZHIPU_API_KEY`. `github-copilot`, `google-vertex`, `cursor`, `gemini`, `codex`, names the
adapter reserves (`OPENCODE_*`, `XDG_*`) and a run without a model take none.

What Tarmind does:

- A key that is unset or empty stops the run before any step.
- Only the CLI process of the assigned step gets the key, in every attempt. Its arguments, prompt, check commands
  and other steps do not.
- The key and its hex, percent-encoded, Base64 and JSON-escaped forms are masked in events, results, the run store,
  exports, CLI output and `serve` responses (forms only from 8 bytes up).
- An output of the step that holds the key is not accepted (`agent_output_holds_secret`).
- On Linux and macOS, in a Git work tree, the step's changed files are searched for the key. A hit is recorded;
  `--policy-mode enforce` blocks the step (declare `policy: {network: on}` for it).
- The key is not stored. `runs resume` reads the variable again and refuses when it is missing; a replaced key
  is used, with the warning `secrets_not_compared`.
- Before `runs resume` retries a step with a key in a shared folder, it searches the files there that differ from the
  commit the run started from (the last commit, when the graph file is in another repository), untracked and ignored
  ones included, for the key. In audit mode a hit is recorded and the step runs. In enforce mode a hit, or a folder that
  cannot be searched, refuses the resume before anything is written (`E_RESUME_SECRET_SEARCH`): the run stays interrupted
  and keeps its accepted work. The refusal names the steps and files and does not say who wrote a file, so a project
  `.env` with the same key counts too: remove the key from the named files and resume again. The search covers the files of the work
  tree, the most recently modified first, up to 256 files and 32 MiB for the ignored ones and as much for the others; it
  is reported as incomplete when more is there, the start commit is unknown, `HEAD` is not that commit, or the index
  holds other content.

What it does not do:

- It does not protect the key from the agent program. The program reads its own environment, sends its context to
  the model provider and has the network. Use a key with a small scope and a spending limit, and revoke it when a
  run reports it.
- A value that was split, hashed or transformed in another way is not recognized.
- With `--record-diffs` the checksum (SHA-256) of a changed file is kept, taken before masking, also of a file that
  holds the key.
- The file search looks for the value as it is, in the files the step changed, and reads at most 256 files, 8 MiB
  a file and 32 MiB in all. It does not search what was there before the step started, for example from an earlier
  run or an interrupted step. Delete a file that a run reports.
- With `isolation: worktree` in audit mode a reported file is also committed to the run's `refs/tarmind/...` refs
  in your repository, so deleting the file is not enough: remove those refs too (`runs worktrees` lists them).
- After you replace a key, the old value is no longer masked or searched.

## Installed Codex adapter (F1.2)

Opt in explicitly to authenticated Codex execution:

```bash
tarmind run graph.yaml --adapter codex --codex-bin /absolute/path/to/codex --redact-env HOME --redact-env PATH --json
```

The Agent node uses `adapter: codex`, an absolute Git worktree root with HEAD,
and explicit `environment_refs` such as `[HOME, PATH]` for authentication and
tools. Only referenced variables are forwarded. Every set variable an Agent
node's `environment_refs` names must also be passed as `--redact-env NAME`, or
`run` stops with a usage error naming it (ADR-0058); redacting `HOME` masks
paths under it in events. The supported protocol was
verified against Codex CLI `0.163.0-alpha.10.2`; required flags are detected at
run time. Codex uses `workspace-write` (it limits writes, not reads), approval policy `never`, no shared
daemon and ignored personal configuration; saved execution rules are skipped when the CLI lists `--ignore-rules`.

Changed paths compare working-file and index snapshots before/after execution;
unchanged dirty/staged/untracked files are omitted. Evidence records observed
changes, not authorship. Keep the workspace otherwise idle. Ignored/outside
contents are excluded. Baseline paths remain observable if newly ignored;
newly exposed initially ignored files/directories fail safely because their
pre-run contents are unknown. Set ignore rules before execution and rerun.
`allowed_paths` is advisory. A schema-3 `node_evidence`
event records adapter/version and paths even without a `changed_files` output
port. Event decoding retains schema-1 compatibility; CLI envelope stays v1.

Darwin/Linux process groups cover ordinary descendants with bounded shutdown;
deliberately escaped groups are outside this guarantee. Other platforms fail
closed. Progress is bounded static status text; summaries/artifacts are graph
outputs only, with usage and raw provider metadata absent. See
[ADR-0010](adr/0010-codex-process-and-observed-evidence.md) and the
[real smoke evidence](validation/F1.2-codex-smoke.md).

## Normalized Agent progress (F1.3)

Event schema 3 added `text_delta`, `tool_call_started/finished`,
`command_started/finished`, `file_changed`, `status` and `progress_omitted`; events are now written at
schema 29. Runtime-owned run/node IDs correlate progress, and progress of a loop attempt also carries its
`attempt_id`. The
optional normalized adapter interface preserves legacy adapters and callbacks.
Codex projects supported JSONL public item fields: completed assistant text,
tool names/statuses, command IDs/statuses/exit codes, reported changed paths,
and finite statuses. Completed text does not imply token streaming. Command
argv/output, tool arguments/results, provider errors, unknown records and
private reasoning are excluded. Reported file progress is distinct from final
Git-derived observed evidence.

Observed executors require UTF-8-safe redaction values and a UTF-8-safe
secret-absent marker; unsafe configurations fail before execution. Normalized
string fields reject invalid UTF-8 before JSON encoding. Legacy byte-only log
executors retain arbitrary-byte redaction and base64 serialization.

Normalized content is capped at 16 KiB; public text is redacted before splitting
on UTF-8 boundaries. Structured records exceeding that cap are ignored.
Redaction holds only undecidable secret-prefix tails, with at most 16 active
text source IDs; completed tails release their slots. If malicious/interleaved
sources exhaust those slots, new sources are ignored while full and a finite
`progress_limited` status is emitted once. The memory for secret tails depends
on configured secret lengths. Malformed, duplicate-key and oversized optional
Codex records are skipped, draining oversized lines with bounded storage. Valid
following progress and final results still succeed; explicit provider failure,
process failure and invalid required final results still fail. See
[ADR-0011](adr/0011-bounded-normalized-progress.md).

## Deterministic Gates (F1.4)

Gate nodes accept explicit bound data and emit a typed `gate_check` fact before
finishing. Green publishes the declared `verdict: green`; red fails the Gate
and skips dependents without publishing accepted outputs. Operational errors
and cancellation never manufacture a verdict. Gate and Shell work without
an installed agent or remote service.

Checks support exact JSON scalar predicates, advisory reported-file scope,
and fixed `/usr/bin/diff` comparisons of confined regular files. Arbitrary
commands, options and environment injection are rejected. The trusted system
diff reads preopened descriptors; this narrow operation is not a general
process sandbox. Evidence captures 8192 redacted bytes per stream, counts
omissions, and labels reported scope explicitly. See
[Gate contract](graph-spec.md#gate-node-f14) and [ADR-0012](adr/0012-gate-node-contract.md).

Try `go run ./cmd/tarmind run docs/examples/gate.yaml --input 'candidate={"ready":true}'`.
Use `false` to see red block the dependent Shell.

F1.5 results use `check_result_version: 1`, required `duration_ns` (zero is
known zero), and `scope.checked_inputs` listing the actual checked port names.
This scope does not grant correction permissions. Each evidence item has a
kind/source and may include a file (optional positive line), test, diff or
opaque artifact reference. Reference state `known` means an identifier was
supplied; `unavailable` and `invalid` carry diagnostic reasons. No resource
lookup is performed. Schema 4 minimal Gate facts decode separately without
invented scope/duration. See [ADR-0013](adr/0013-check-result-contract.md).

## Scoped unit retry (F1.7)

Opt in with top-level `units: [a, b, c, d]`, an unordered set of loop Agent
or loop Shell node IDs (node IDs have at most 128 characters). Each sibling node is one
static retryable unit. Existing bindings select accepted green values; red
candidates stay private and only their unit receives another bounded attempt.
The coordinator accepts each unit once and preserves accepted port provenance.
CLI nodes expose accepted_attempt_id, and retained schema7 Return Envelopes link
the exact sanitized check/attempt/source. Absent units preserves F1.6 behavior.

All Agent producer/check cycles sharing a checkout serialize in unit-mode.
Distinct proven physical Git worktrees can run concurrently; advisory disjoint
paths do not grant concurrency in a shared checkout. Shell units are not
serialized in a shared checkout, so they should use `isolation: worktree` when
they write files. Bounded declared conflict
facts describe potential overlap/unknown scope or identity. Scope is advisory:
accepted runtime values remain immutable even if another unit changes their
files. Git-observed scope enforcement is F1.8 (below); filesystem isolation is the opt-in F3.1 worktree mode (`isolation: worktree` on a unit).

See [the example graph](examples/scoped-retry.yaml),
[ADR-0015](adr/0015-return-envelope-and-unit-acceptance.md) and the
[real-Codex demo](validation/F1.7-real-codex-demo.md), executed once on
2026-11-17 against Codex 0.169.0.

## Test command as a loop check (F1.4b)

A loop's embedded Gate with `kind: test_command` runs a command and is green on
exit 0. Any other exit is red and the loop corrects it, except 126 and 127: the
command, interpreter or a file it runs is missing or cannot be executed, so the
node fails at once as `check_broken` (run exit 4). It runs as your user. On Linux it is held to fixed limits when it
says `confinement: required`, and in enforce mode the check of a Shell node is held to the node's `paths.write` and
`network: off` ([graph spec](graph-spec.md), [security model](security-model.md)); neither is a sandbox. Where the
limits of `confinement: required` cannot be applied, the run is refused before it starts
(`E_CONFINEMENT_UNAVAILABLE`), and a start that cannot be confined fails the node (`E_CONFINEMENT_FAILED`, or
`policy_blocked` where the policy holds the check too). The check runs in the workspace the node wrote, so a node that
may edit the tests or the check script can change what is checked. To limit this,
keep the check program (and, if possible, the tests) outside the node's workspace
and name them by absolute path, or put a Human node after the loop and review the
changed files. A node's `policy` `shell` and `commands` also govern this command.
See [F1.4b](features/F1.4b-test-command-loop-check.md).

## Changed-files scope check (F1.8)

An Agent loop may use embedded Gate `kind: changed_files_scope` with
`mode: warn|deny`. The runtime captures a Git baseline before the first attempt
and compares actual index/worktree state afterwards, including untracked,
ignored and deleted files; renames check both paths. Adapter-reported
`changed_files` are metadata only. Deny violations are red and enter the bounded
correction loop; warn violations stay green with visible evidence. This detects
out-of-scope writes after the fact; it does not prevent them or isolate the
workspace (F3.1). See the [example graph](examples/changed-files-scope.yaml),
[graph-spec](graph-spec.md) and [ADR-0016](adr/0016-changed-files-scope-check.md).
