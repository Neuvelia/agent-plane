# Security model - initial constraints

## Principle

Tarmind executes code and commands on developer machines. Security is therefore a core runtime property, not a later UI feature.

## Phase 0 trust model

Phase 0 is a local developer prototype, but it must preserve seams needed for safer later execution.

Treat as untrusted:

- graph files;
- command arguments;
- paths and working directories;
- process output;
- future agent output;
- future remote control messages.

## Required defaults

- bind future local HTTP APIs to loopback unless explicitly configured otherwise;
- prefer structured argv execution over shell string concatenation;
- pass environment values explicitly where practical;
- do not place raw secrets in graph definitions;
- do not emit known secrets into structured events;
- preserve process cancellation/cleanup seams;
- do not send repository content to remote services implicitly;
- use least privilege for future node permissions.

## Secret rule

The graph contains only references such as:

```text
secret_ref: env/GITHUB_TOKEN
```

Secret resolution belongs to the execution environment, not the graph authoring format. The `env` provider and
Shell nodes are implemented (F3.8, ADR-0029): values are resolved once per run, delivered only to the assigned
node through its environment and redacted from events and output. This limits who receives a value and detects
leaks afterwards; it does not protect a value from the process it was granted to. The `local`
(keychain) provider is not implemented. An Agent node can be granted its own login key only, with an adapter that
accepts one (ADR-0101). That key is delivered to the CLI process of the node, masked like any secret, checked for in
the node's outputs and changed files, and read again by a resume; the agent program itself holds it, sends its context
to a remote model and has the network. [How to give an agent its key](cli.md#give-an-agent-its-key) lists what is
protected and what is not. The execution policy (F3.9a) refuses some launches and changes, listed in
`docs/graph-spec.md`; it is not a sandbox either.

On Windows, delivery to a Shell node and masking work the same way. The files a step changed are not searched for its
secret there: audit mode records that the search was not done, and enforce mode refuses the whole run when a step holds a
secret, before the secret is read. Output in UTF-16, which some Windows programs print, is not yet masked on any
system. A search that was not done, or was done in part, does not mean that the files are clean: the command line and the
desktop say "not searched for secrets" or "searched in part", and the permissions report warns before the run
where no search is possible.
Delivery, masking, the audit record and the refusal are checked on a Windows runner; the tests are listed in the
[F3.8 spec](features/F3.8-secrets-references.md#windows).

What enforce mode holds differs by node type and platform:

| Permission | Shell node, Linux | Shell node, macOS or Windows | Agent node with `isolation: worktree` (Linux, macOS) |
| --- | --- | --- | --- |
| `shell`, `commands` | a refused command never starts | a refused command never starts | not enforceable: the run does not start |
| `paths.write` | the kernel refuses the write, or the run or node does not start | not enforceable: the run does not start | a change in the node's own worktree outside the paths is never integrated; the write itself is not blocked (see below) |
| `network: off` | no network interface (Unix sockets with a file path and vsock stay reachable), or the run or node does not start | not enforceable: the run does not start | not enforceable: the run does not start |

An Agent node with `paths.write` and no `isolation: worktree` does not start in enforce mode. Audit mode blocks none of
these. Blocking an Agent's write itself is the later entry F3.9g.

**The policy on Windows** is supported for Shell nodes, with these limits. This is about the policy only: Windows itself
is not a supported platform (see the [README](../README.md)).

- `shell: off` and `commands` are enforced in enforce mode: a refused command never starts. Audit mode only records the
  refusal. They govern the command the runner starts, not what that command starts: an allowed `cmd.exe` or PowerShell
  can run any other program.
- `paths.write` and `network: off` are not enforced. Enforce mode refuses the run before it starts
  (`policy_unenforceable`). Audit mode runs it and records both as `unobserved`: a write outside the paths is not noticed.
- Enforce mode refuses a run in which a step holds a secret (see above).

Stronger confinement on Windows is the later entry F3.9e. The
[F3.9 spec](features/F3.9-execution-policy-v0.md) (section D) lists what is proven on a Windows runner.

The Agent check is per worktree: what one Agent writes into another node's worktree is judged by that node's rules. A
write anywhere else outside its worktree, Git refs included, is not seen. The `test_command` Gate of an Agent node runs
with the runner's rights unless it asks for `confinement: required`. A resume that turns enforce mode on keeps what an
earlier audit run integrated. Agent steps do not run on Windows: the run is refused in preflight, although the
permissions report shows `contained`.

A node's `shell` and `commands` policy governs the command the runner starts for it, including its loop's
`test_command` Gate; it does not confine what that process does or starts. In enforce mode on Linux, `paths.write` of a
Shell node does confine where that command and its descendants write (F3.9b T8, ADR-0094), and `network: off` gives
them no network interface (F3.9b T9, ADR-0096); either gives them no terminal. Both also hold the node's loop's
`test_command` Gate, which may get a localhost of its own (F3.9f, ADR-0068).

A `test_command` Gate can also ask for limits itself, with `confinement: required`, on Linux, in any policy mode and in
the loop of a Shell or an Agent node (F3.9f, ADR-0068). The check then has no network (only a localhost of its own,
where the system allows one), writes only below its `cwd` and a private temporary directory, and cannot read the files
of a fixed list of credential locations below `HOME`. Where these limits cannot be applied, the check does not run.
A check that neither asks for them nor belongs to a Shell node with an enforced `paths.write` or `network: off` runs
with the runner's rights. `confinement: required` confines the check only, not the Agent that wrote the code.

Some distributions restrict the user namespaces these limits need. Ubuntu 24.04 does so by default through AppArmor
(`kernel.apparmor_restrict_unprivileged_userns = 1`). Measured there on a GitHub runner on 2026-12-31, the limits were
accepted but the check's command could not be executed (`exec: permission denied`), so preflight refuses the run with
`E_CONFINEMENT_UNAVAILABLE` before anything starts. The likely cause is the AppArmor profile that Ubuntu puts such a
process under; which of its rules refuses the command is not known. Only a change of the system's AppArmor policy by an
administrator could allow it. That setting protects the whole machine: Tarmind never changes it, and turning it off is not
recommended as a default. An AppArmor profile for Tarmind alone has not been tried.

Unix sockets with a file path and sockets outside network namespaces (vsock) stay reachable under these limits.
Nothing that is not named above is confined: commands still read every other file the user can read (under
`confinement: required`, the credential list excepted), reach the network unless it is taken away as above, signal the
user's other processes (the runner included), change flags of the user's files as `chattr` does, and ask a service to
act for them, such as tmux, Docker or the user's systemd. There is no limit on CPU, memory, disk or the number of
processes. These limits are not a sandbox; the [F3.9f spec](features/F3.9f-check-confinement.md) lists what a check's
limits do not protect.

A bind mount or hard link inside an allowed folder leads outside, and
`./` at a repository root includes `.git`, whose hooks a later `git` command runs. With Landlock version 3 or 4, a step
with `CAP_SYS_ADMIN` can still type into a terminal. A `test_command` Gate runs in the
workspace its node wrote, so it is evidence only as far as the node could not change the check
(F1.4b, "Security / trust considerations").

A graph or `--input` that contains the resolved value of an assigned secret fails preflight with
`secret_value_in_graph` or `secret_value_in_input` before the store copies the graph and before `run_started`
(F3.8 requirement 12). The diagnostic names the secret and the location, never the value. A secret declared but
assigned to no node is not resolved, so this check cannot see it. A very short secret (1-3 characters) is redacted in
unrelated text and refuses unrelated graphs; this fail-loud behavior is a deliberate v0 trade-off.

Validation diagnostics and executor configuration errors run before that guard, so they never echo author text that
fails the grammar it was typed for: a key, id, reference or type outside the graph identifier grammar, or an
environment variable name outside the identifier grammar, is replaced by `<invalid identifier>`, a position or a
field name, and the location points at the enclosing collection (`nodes`, `inputs`). Keys of undeclared run inputs
and `--input`/`--redact-env`/`--approve`/`--reject` text that is not a declared name are never echoed, even when it looks like an identifier. Text that
matches the grammar is graph structure and is still quoted, so a secret that happens to be a valid identifier can
appear in a diagnostic; `run` and `serve` then refuse the graph with `secret_value_in_graph`, `graph validate` does
not resolve secrets and cannot. YAML parse errors (#719), Agent and Gate configuration errors (#720) and the messages of
refused graph edit operations (`internal/adapter/yamlgraph/edit`, #721) follow the same rule; the `node`, `edge` and
`path` fields of an edit error still hold what the operation named. Not yet covered: the `serve` refusal of an
unregistered adapter shows the adapter name, only shortened.

## Resume of an interrupted run

A resume trusts only what the nodes of the run could not have written, as far as the product can tell (ADR-0070,
amendment 2026-12-26). The store of a resumable run lies outside the workspace of every Agent node that works in the
shared workspace; `runs resume` starts only the adapter binaries its own flags name; the graph file and the stored
`graph.yaml` must both match the recorded version; and decisions taken over from the log are named. Shell nodes and
command Gates that no policy or `confinement: required` holds run with the user's rights and can write any store, so this does not cover them. The log and the launch
manifest are not signed.

## Run store and Git

A run store directory that the runner creates gets a `.gitignore` holding `*`, so Git does not offer run history
for a commit (ADR-0027). A store that already existed, or one placed in an existing directory, gets no such file:
add the ignore rule yourself. This is not access control: every process running as the user can read the store.
On Linux and macOS a new store is readable by the user only. On Windows it is created readable by the user, the system and
administrators only. It holds only on a volume that keeps access
rights, such as NTFS or ReFS: on FAT32 or exFAT the store is open to everyone who can use the drive, without a warning. A
file server that does not know your account can refuse to create the store; create the folder yourself first, readable
only by you. A store folder that already exists, including one an
earlier version created, keeps its access rights: on Windows those are often the ones of the folder it lies in, so choose
a folder that is private to you.

## Terminal output

Node output, agent text, file names and graph text are untrusted. When stdout or stderr is a terminal, the CLI shows
control, bidirectional and other invisible characters as escapes, so this text cannot move the cursor, clear the
screen, rename the window or reorder a line. Pipes, files and JSON documents are byte-exact: whatever displays them
later must treat them as untrusted. JSON stays exact on a terminal too, and JSON encoding leaves some of these
characters (such as C1 and bidirectional controls) unescaped. A line break is kept, so text can still hold a line
that reads like a message of the CLI. A character device that is not a terminal is treated as one.

This covers only what the CLI itself prints. It does not confine a node: a node process can still open the terminal
directly (for example `/dev/tty`), write control characters to it and, where the kernel allows it, type a command into
the user's shell. The exception is a Shell node whose `paths.write` enforce mode holds (ADR-0094): it has no controlling
terminal and can write to none. A Windows terminal that gives the program a pipe
instead of a console (Git Bash or mintty without ConPTY) is not recognised as a terminal, so its output is not
escaped; this case is not tested.

## Redaction forms

Secret references and `--redact-env` values are redacted raw and, from 8 bytes up, in hex, percent-encoded,
Base64, JSON-escaped, line-ending and per-line forms (ADR-0029), also without surrounding white space when that
leaves 8 bytes or more. Redaction is best effort: other transformations, such as an encoding wrapped over lines, are
not recognized. The workspace scan looks for raw values in the content and names of changed files; only enforce mode
stops a run for one.

## Future blast radius model

Expected classes:

```text
L1 contained/reversible  -> deterministic checks may auto-open the gate
L2 wide/reversible       -> stronger checks and trajectory review
L3 hard to reverse       -> human gate remains closed by default
```

Examples of L3 include production data writes, destructive migrations, deletion, and money movement.

Model confidence is not a sufficient reason to open a high-consequence gate.
