# ADR-0094 - Landlock confines the writes of a Shell node

**Status:** accepted (owner, 2026-12-29)
**Date:** 2026-12-29
**Amends:** ADR-0029 (decision 8, Shell `paths.write` on Linux)

## Context

ADR-0029 chose a helper of the same binary that applies Landlock for Shell `paths.write`. F3.9a refused such a node
in enforce mode, because nothing held it. F3.9b T8 builds the helper. The trial of spike 13a (Linux 6.6, Landlock
version 3) showed that ordinary commands (`go build`, `git status`, `npm`, a Python temporary file) work when the node
also has a temporary directory and `/dev/null`, and fail without them.

Requirement 13 left open what "held" means for a pattern that names one file, for an isolated node and for a
`test_command` Gate. The approval level (F3.9d) relies on `applied`, so the word must not cover a gap.

## Decision

1. **What is held.** In enforce mode a Shell node with `paths.write` runs with write access to the directories its
   patterns name, to a private temporary directory that its `TMPDIR` names and to `/dev/null`, `/dev/zero` and
   `/dev/full`. Everything it starts inherits this. A write elsewhere is an ordinary permission error of the command;
   the record says `prevented` and `applied: true` (requirement 17).
2. **Only what is held exactly is accepted.** The state is `unenforceable`, so enforce mode refuses the run, when:
   - a pattern names a single file. A rule for its parent directory would also allow its neighbours, and a rule for
     the file would not let the node create or replace it. This replaces "enforced at its parent directory" in
     requirement 13;
   - the node has `isolation: worktree`: its patterns start at a worktree that exists only once the node runs;
   - its loop has a `test_command` Gate, whose process nothing confines yet (F3.9f). Changed by F3.9f T4: the Gate is
     held to the same directories, so this no longer refuses the node (ADR-0068, amendment 2026-12-30, item 3);
   - a pattern names a directory and a file has that name (`build/**` where `build` is a file);
   - a pattern goes through a symbolic link, also one that stays inside the `cwd`: the launcher follows none;
   - the kernel has no Landlock, or one older than version 3 (Linux 6.2), which cannot refuse to truncate a file.
3. **How it starts.** The runner starts its own binary with a fixed argv. Open directories, the command and its
   environment go over inherited descriptors, never over argv or the helper's environment, so the helper resolves no
   path and no secret value is visible there. Every other open file is kept from the command, because the kernel does
   not restrict what is already open. The helper gives up the terminal (decision 7), restricts itself, gives up new privileges, tries one allowed
   and one refused write, and only then becomes the command. The process ID, argv, environment (except `TMPDIR`),
   working directory and exit code of the command are what they were.
4. **Fail closed.** If any step fails, the command does not start and the node ends `policy_blocked` with
   `enforcement_unavailable`, also when the helper itself cannot be started. A command that is missing or cannot be
   executed stays a start failure, as without a policy.
5. **Directories.** The grant starts at the `cwd` that preflight resolved and recorded. At the start that path must
   hold no symbolic link and must still be the directory the command starts in; a neighbour that replaced it gets the
   node blocked, not the grant moved. A named directory that does not exist is created first, because the kernel can
   only grant what exists. A `cwd` that is missing is a start failure, as without a policy.
6. **Audit mode confines nothing** and keeps recording out-of-scope writes from the Git comparison, so its state is
   `detected` or `unobserved`, never `prevented`.
7. **No terminal.** A process can put text into the input of its controlling terminal (`TIOCSTI`), also when it opened
   the terminal for reading only, and the user's shell runs that text unconfined after the run. Two measures close
   this, and each is proven on its own:
   - the helper gives up the controlling terminal (`TIOCNOTTY`) before it becomes the command, on every version, and
     checks that `/dev/tty` cannot be opened. "No terminal" is fine; any other answer, a missing `/dev/tty` included,
     refuses the start. The process stays in its group and session, because the runner ends a node by its group;
     a new session is neither needed nor possible for a group leader;
   - from Landlock version 5 (Linux 6.10) the kernel also refuses commands (`ioctl`) to every device the step opens,
     except the three harmless ones. This covers `TIOCSTI` and the console's paste command (`TIOCLINUX`) on any
     terminal of the user.

   The runner gives a step `/dev/null` as input and pipes as output. The helper refuses a standard stream that is a
   terminal or another device, because the kernel does not restrict what is already open.
8. **No device nodes.** Making a device node is refused also in an allowed directory. Only an administrator could make
   one, and it would lead to the disk or terminal behind it.

**Note (F3.9f, ADR-0068, amendment 2026-12-30).** The same helper also holds a loop's `test_command` check, which asks
for more than a Shell step: its writable tree can differ from its working directory, and with `confinement: required`
reading is limited too. The decisions above are unchanged for a Shell node's own command.

## Alternatives considered

### Enforce a single-file pattern at its parent directory

Pros: more graphs run in enforce mode.

Cons: the record would say `applied` while other files can be written; finding them needs a Git work tree.

### Confine from the parent, without a helper

Pros: no second start of the binary.

Cons: Landlock restricts the calling thread for good. Go offers no safe place between fork and exec to do it.

### A container or user namespace

Pros: also covers reading and the network.

Cons: not available on every distribution, and a much larger change of what the command sees.

## Consequences

### Positive

- Enforce mode can run a Shell step that writes, and a write outside its directories does not happen.
- A Shell node with `paths.write` and `network` both held can reach approval level L1 once T9 holds the network.

### Negative / trade-offs

- It is not a sandbox. Reading (what the user types into a terminal included), the network, and file mode, owner,
  times and extended attributes are not covered. Neither are the flags that `chattr` sets on a file of the same user
  outside: they are commands to a file, and version 5 refuses only commands to devices.
- A service outside the node's processes that acts on request is not covered. Examples: a running tmux server (it can
  also type into the user's shells), an X server, the Docker daemon and the user's systemd (`systemd-run --user`).
- The step can send signals to the user's other processes, the runner included, so it can stop them. Landlock could
  refuse this from version 6; it is not used.
- Hard links and bind mounts that already exist inside an allowed directory lead to where they point, also outside.
- `./` at the root of a repository includes `.git`. The step can write hooks and configuration there, which a later `git`
  command of the user runs unconfined. Name narrower directories to avoid it.
- With Landlock version 3 or 4 (Linux 6.2 to 6.9) a step that runs with `CAP_SYS_ADMIN`, for example as root, can still
  open a terminal by its own name (`/dev/pts/N`) and type into it. An ordinary user's step cannot.
  Such a kernel also lets any step change the settings of a terminal of the same user.
- Tools that write to a cache in the home directory need that cache moved, for example with `GOCACHE` in `env`.
- The temporary directory is removed when the node ends; a background process that outlives the node loses it. A runner
  that is killed leaves it in the system's temporary directory (`tarmind-node-*`), readable by the user only; nothing
  scans or removes it later.
- `/dev/shm` cannot be written, so for example the locks of Python's `multiprocessing` fail. `/dev/tty` cannot be opened
  at all, and no new pseudo terminal can be made, so a password prompt or `script` fails.
- The command cannot gain privileges, so `sudo` and other setuid programs do not work in it.
- Some cases are refused only when the node starts, so its neighbours may have run: a runner's temporary directory
  (`TMPDIR`) inside an allowed directory, where the refusal cannot be shown, and a symbolic link or file that takes the
  place of a named directory after preflight.

## Compatibility and migration

No graph, event or API change. A graph with Shell `paths.write` that enforce mode refused can now run on Linux with
Landlock. Audit runs are unchanged. The platform probe reports Landlock only from version 3.

## Validation

`TestLandlockConfinesShellWrites`, `TestConfinedCommandWritesOnlyBelowItsDirectories`,
`TestLandlockHelperRejectsTamperedArgv`, `TestUnprovenRestrictionStartsNothing` and `TestConfinedChildIsCancelled`.
For the terminal, on a real pseudo terminal: `TestUnprotectedStepCanTypeIntoTheTerminal` (the attack works without
protection), `TestConfinedStepCannotTypeIntoTheTerminal`, `TestStepWithoutControllingTerminalCannotTypeIntoIt` and
`TestTerminalAsStandardStreamIsRefused`. They skip on a machine without Landlock; with `TARMIND_REQUIRE_LANDLOCK` set they fail instead. The Linux
CI job sets it.
