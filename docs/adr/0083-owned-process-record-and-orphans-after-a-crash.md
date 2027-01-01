# ADR-0083 - Owned-process record and orphans after a runner crash

**Status:** accepted (owner, 2026-12-22, #190: Q1-Q5 = A, as recommended); tasks O1-O7 implemented (no `runs resume` command calls O6 yet)
**Date:** 2026-12-22
**Amended:** 2026-12-22 by the owner (option A): a `runner` line may carry pid 1. Decision 6 below was edited to say
so and records what it replaces.
**Amended:** 2026-12-23 by the owner (#454, three points of O5 confirmed as proposed): `leaked` does not settle an
entry (decision 4), a shifted time namespace reads `unverifiable` (decision 3), exit 130 after an interrupt
(decision 5).
**Amended:** 2026-12-31, accepted (owner, 2027-01-01, #716 D1 = A): on Windows a second lock file
says whether the runner of a run is alive. See "Amendment 2026-12-31" at the end. Not implemented.
**Features:** F3.4 (#190), durable criterion D3
**Extends:** [ADR-0027](0027-durable-run-state.md) (one more non-authoritative file in the run directory) and
[ADR-0028](0028-cancel-timeout-reasons-and-process-ownership.md) (termination of a process group this process did
not start)
**Builds on:** [ADR-0059](0059-process-liveness-judged-per-thread.md) (liveness per thread),
[ADR-0070](0070-resume-and-recovery-semantics.md) (resume), [ADR-0079](0079-loopback-api-cancel-route.md)
(no route addresses a process)

Tasks O1-O7 in the F3.4 spec implement this; their state is recorded there. Product name: Tarmind (in code today: agentplane).

## Context

Criterion D3 of `docs/features/F3.4-cancellation-and-timeouts.md` reads: "a runner crash leaves a record of owned
processes (pid plus start time); on next start Unix orphans are detected and terminated or reported."

Facts on `main` at ef3383ce:

| Fact | Where |
| --- | --- |
| On Unix an owned child leads a new process group; the group id is the leader's pid. The id lives only in memory. | `internal/proctree/proctree_unix.go:17-40` |
| A runner killed with SIGKILL leaves the node process alive. A test asserts it. | `cmd/agentplane/crash_test.go:266-272` |
| On Windows the Job Object has `KILL_ON_JOB_CLOSE`, so the children die with the runner (W4). | `internal/proctree/job_windows.go:105-121`, `internal/proctree/proctree_windows_test.go:253` |
| `Start` returns after the child has started; one goroutine then reaps it. Until that goroutine runs, an exited child is still a zombie and its identity can be read. | `internal/proctree/proctree.go:34-58` |
| The live path stops signalling once its group was seen empty, because the number can be reused. | `internal/proctree/proctree_unix.go:19-21`, `:42-62` |
| An agent CLI and a command Gate have their group swept after a normal exit. A Shell node does not: a background child may outlive a successful node. | `internal/agent/cliproc/process_owned.go:39-42`, `internal/gate/command.go:244-246`, `internal/shell/executor.go:142-155` |
| The run lock is released by the OS when the runner dies. It is also released when the log can no longer be written, while the runner is alive. `serve` then cancels the run. A CLI `run` **keeps executing the graph and starting nodes** (F3.2 amendment A1), so a stored run can read `interrupted` while its runner still works. | `internal/store/lock.go:19-24`, `internal/store/store.go:230-238`, `cmd/agentplane/serve.go:240-246`, `cmd/agentplane/cli.go:294-306` |
| `runs prune` never deletes an unterminated run. | `internal/store/prune.go:14-19` |
| `serve` builds its agent adapters once and shares them between runs; the Shell executor is built per run. | `cmd/agentplane/serveadapters.go:80-89`, `cmd/agentplane/serve.go:257`, `:305-307` |
| Mutating Git helpers of worktree isolation may run for up to 10 minutes; that bound is enforced by the runner, so it dies with it. | `internal/worktree/worktree.go:18`, `internal/gitstate/run.go:85` |

An orphan matters beyond tidiness. F3.3 will let an operator retry an uncertain node; if the first process is still
alive, two processes write the same workspace. The same happens if a run is resumed while its first runner is alive
after a log failure. A free run lock therefore does not prove that the runner is gone.

The hard part is not finding a process but proving it is ours. A pid and a process group id are reused, and a
wrong guess kills an unrelated program of the user.

## Decision

Points marked (Qn) were owner questions; the answers are at the end.

### 1. A private file in the run directory, not an event (Q2)

Each stored run may have `<store>/<run_id>/processes.jsonl`: mode 0600 in the 0700 run directory, append-only. It is
a crash aid about one machine. It is never authoritative run state: no node or run state is derived from it, and the
run reads the same without it. ADR-0027 stands: the event log decides, and the run lock decides whether a run reads
`running` or `interrupted`.

The file has these lines:

| Line | Fields | Written |
| --- | --- | --- |
| `runner` | format version, boot identity, pid namespace (Linux), runner pid and start time | when a runner opens the run directory for writing, before its first event |
| `starting` | entry number, kind (`shell`, `agent`, `gate`, `git`), node id | before the process is started |
| `started` | entry number, pid, start time | after the start, before the runner reaps the child |
| `ended` | entry number | when the start failed, or the group was seen empty |
| `incomplete` | reason (`write_failed`, `log_failed`, `size_cap`) | when the runner stops recording (decision 2) |
| `closed` | none | when the runner is done with the run but something may be left |
| `resolved` | entry number, outcome | by the command of decision 5 |

A `runner` line starts a segment; the lines up to the next `runner` line belong to it.

- **One writer.** Only the holder of the run lock writes or removes the file. When the event log fails, the runner
  first stops recording (`incomplete`, reason `log_failed`) and only then releases the lock; record writes from
  concurrent nodes are serialised with this step. It does not touch the file while it runs on.
- **`ended` is observed, not assumed.** After a process has been waited for, and after any termination, the runner
  checks once, without a signal, whether the group is empty (the ADR-0059 check that `Terminate` uses). This adds a
  check for Shell nodes, whose normal exit does not look at the group today; a remaining child is left alone.
- **Close.** When the run ends in this process, the runner checks every group it has not yet seen empty once more.
  If nothing may be left, it removes the file: all its own groups were seen empty, and every earlier segment is
  from another boot, or is complete with only ended, resolved or `gone` entries. Otherwise it appends `closed`. After
  a log failure it takes the run lock again for this step; any other command that holds the lock at that moment
  refuses and lets go, because this runner is alive (decisions 5 and 7). Later calls from an abandoned executor are
  ignored.
- A clean run therefore leaves no file, and a file that exists after its runner is gone means "something may be
  left".
- A runner without a store (`run` without `--store-dir`) writes no record and has no crash detection. The spec
  states this limit.
- **Which processes (Q5):** Shell nodes, agent CLIs, command Gates (`diff` and `test_command`) and the mutating
  Git helpers of worktree isolation. Not recorded: read-only Git inspection, preflight Git commands (no run
  directory exists yet) and capability probes (they belong to no run).

### 2. Durability relative to process start

Lines are written with `write(2)` **without fsync**. The page cache survives the death of the runner. A power loss
or a kernel crash can lose lines, but it ends the processes too, so there is nothing to find.

The pid is not known before the start, so a window between start and record cannot be closed by ordering alone.
It is made visible instead:

- `starting` is written first. A crash between the start and `started` leaves an entry without an identity. It is
  reported as `unidentified`: "a process may have been started and cannot be identified". It is never signalled.
- If the identity cannot be read, the healthy child is **not** killed; the entry stays `unidentified`.
- A missing `ended` is harmless; decision 3 checks the identity anyway.

**Recording never decides whether a node runs.** F3.2 A1 stays as it is: a CLI run survives a full disk. The runner
stops recording for the rest of the run, and starts processes as before, in three cases: a line cannot be written,
the event log failed, or the size cap is reached. The gap is made visible:

- One stderr line per run says that the process record is incomplete, why, and that processes started from now on
  will not be found after a crash.
- An `incomplete` line is attempted, after a newline if the failed write left a torn line. Reports then mark the
  record as incomplete (`"complete": false` with `--json`), and so they do for a malformed line or an
  interrupted run that has no file.
- On a full disk the `incomplete` line may fail too; then stderr is the only sign. Reports therefore speak of
  "recorded processes" and never state that nothing else is running.

**Size cap.** The file holds at most 4 MiB. Process entries stop at 3 MiB with `incomplete` (`size_cap`); the rest is
reserved for `incomplete`, `closed`, `runner` and `resolved` lines. No node fails because of the cap.

### 3. Identity, and what counts as proof

An entry is compared with the machine only if the boot identity and, on Linux, the pid namespace of its segment
match. The boot identity is compared first.

| | Linux | macOS |
| --- | --- | --- |
| Boot identity | `/proc/sys/kernel/random/boot_id` | sysctl `kern.bootsessionuuid` |
| Pid namespace | inode of `/proc/self/ns/pid` | none |
| Start time | field 22 of `/proc/<pid>/stat` (clock ticks since boot) | `p_starttime` of `kern.proc.pid` (microseconds) |
| Group members | `/proc/*/stat`, field `pgrp` | `kern.proc.pgrp` |

`kern.boottime` is not used on macOS: it moves when the clock is adjusted. The macOS column comes from the
documented interfaces and `golang.org/x/sys/unix` v0.28.0, which is already a dependency; it has **not been run on
a Mac**. Task O1 must prove it in the macOS job of `ci.yml`. A platform or host where any value cannot be read
gives `unverifiable`.

*Amendment 2026-12-23 (owner):* on Linux this includes a time namespace with a shifted boot clock, which moves the
start times a reader sees. A runner there records no host and a reader there compares nothing, so everything is
`unverifiable` and nothing is signalled. The record format does not change.

A namespace inode number can be reused within one boot, but only after every process of the old namespace is gone. A
match on a reused number therefore hides no orphan. It yields `gone`, or `leader_gone` for a stranger's group, which
is never signalled; a false `confirmed` would also need the same pid with the same start tick.

Two kernel facts carry the proof, both checked on Linux 6.18 while writing this ADR: a zombie leader still shows
its start time, and a pid is not handed out again while a process group with that number still has a member.

**The runner** of a segment has its own state, separate from the state of its processes:

| Runner | Condition |
| --- | --- |
| `alive` | the recorded pid exists with the recorded start time, and at least one of its threads is not a zombie (ADR-0059; on macOS: the process is not a zombie) |
| `over` | a `closed` line follows; or the boot identity differs; or the pid does not exist, has another start time, or is a zombie by that rule |
| `unverifiable` | another pid namespace, an unreadable value, an unknown format version, or a missing or malformed `runner` line |

**A process entry** without `ended` or `resolved` has one of these states, whatever the runner's state:

| State | Condition |
| --- | --- |
| `confirmed` | the recorded pid exists with the recorded start time and still leads its own group, and the group has a live member (ADR-0059); the leader itself may be a zombie |
| `leader_gone` | the leader no longer exists, but a group with that number has live members |
| `gone` | no live member; or the pid now belongs to a process with another start time, which proves the old group had emptied |
| `other_boot` | the boot identity differs: after a reboot nothing recorded can be alive |
| `unidentified` | `starting` without `started` |
| `unverifiable` | another pid namespace, an unreadable value, an unknown format version, or anything no other row describes |

**What may be signalled** is a separate question: only a `confirmed` group whose runner is `over`, only while the run
lock is held, and only by the command of decision 5. No other state is ever signalled (`leader_gone`: Q3).

A store that is copied to or shared with another machine also reads `other_boot`. Using one store from two machines
at once is not supported by this record.

**Surviving descendants.** While the leader exists, the whole group is ours, because a group's id cannot be reused
while it has members. Once the leader is gone, the group is either our descendants or, if ours emptied and the
number was reused by a leader that has also exited, a stranger's. The start times of the members cannot tell these
apart, so the state is `leader_gone` and it is reported only. A descendant that left the group (`setsid`) stays out
of scope, as in ADR-0010 and F3.4.

### 4. Who reads the record, and when

Reading never signals anything and never writes.

*Amendment 2026-12-23 (owner):* wherever this ADR speaks of a `resolved` entry as finished, `leaked` is excepted. A
process that survived SIGKILL is classified like an entry without `resolved`: it stays in the reports, counts for
resume (decision 7), keeps the file from being removed, and can be terminated again. A later `resolved` line
replaces the outcome.

- **`agentplane runs orphans [RUN_ID] [--store-dir DIR] [--json]`** (new) reports the runner's state, whether the
  record is complete, and every entry that is not ended, resolved or `gone`, for one run or for every run in the
  store. While the run lock is held it says only that the run is running. If the lock is free and the runner is
  `alive`, it says that the run is still being executed without a log; its processes are not orphans.
- **`runs show`** adds the same report for that run, on stderr in human output and as an additive `processes`
  member with `--json`. `runs list` is unchanged.
- **`serve`** checks once after its announcement, in the background like retention
  (`cmd/agentplane/serve.go:129-138`). It skips runs whose lock is held or whose runner is `alive`, and prints one
  stderr line if there is anything to say: the number of `confirmed` orphans, the number of unproven entries
  (`leader_gone` and `unidentified`), the number of incomplete records of this boot, and the command to run. This is
  the "on next start" of D3. It scans only `processes.jsonl` files and parses no event log.
- **`agentplane run`** does not scan the store.
- **Resume:** decision 7.

### 5. Termination is one explicit command (Q1)

`agentplane runs orphans RUN_ID --terminate [--cancel-grace D]` stops the `confirmed` groups of one run. A run ID is
required; there is no "terminate everything".

1. Take the exclusive run lock without waiting. If it is held, exit 1 with `run_locked` and signal nothing. Under the
   lock, if any recorded runner is `alive`, exit 1 with `runner_alive` and signal nothing. The lock is kept until the
   command ends, so a second command, a resume and prune cannot run at the same time. While it is held, readers show
   the run as `running`; that lasts at most the bounds below per group.
2. Classify the entries under the lock. Skip every entry that is not `confirmed` or whose runner is not `over`.
3. Apply the ADR-0028 contract: SIGTERM to the group, grace (default 5 s), SIGKILL, verify empty within 1 s, with
   liveness by ADR-0059.
4. Before **every** signal, prove the group again: either the leader still matches, or a member seen in an earlier
   proven snapshot (pid and start time) is still in the group. Such a member shows that the group never emptied, so
   its number was not reused. Without that proof stop, and report `leader_gone`.
5. Append `resolved` with `graceful`, `forced`, `already_exited` or `leaked`. Exit 0 when every confirmed group is
   empty, 1 when one is not, 2 for a usage error.
   *Amendment 2026-12-23 (owner):* after an interrupt the exit code is 130, also when the current group was emptied.

Between the last check and the signal, a gap of microseconds remains in which the group would have to empty, be
reaped and have its number reused. The live path has the same gap today (`internal/proctree/proctree_unix.go:73-81`). It is accepted.

No event is appended. The run stays `interrupted`, its log stays byte-identical, and the command does not decide a
node's state. Appending to a closed log belongs to resume (F3.3). There is no API route and no desktop control;
ADR-0079 decision 7 (no route addresses a process) stands.

### 6. Content, permissions and trust

- **Never recorded:** argv, the executable name, environment names or values, working directory, any path, output,
  user name. The node id is already in the event log.
- The pid and the boot identity are local machine data. The report prints pids, never the boot identity. The file
  is excluded from `runs export` (built from events, `internal/adapter/runexport/build.go:27`) and must stay out of
  the F3.11 bundle.
- **The file is untrusted input.** A node process runs as the same user and could write to it. The reader accepts
  only a regular file (no symlink) up to 4 MiB. It refuses a `started` pid below 2, which `kill` would read as "my
  own group" or "every process", and a `runner` pid below 1. Pid 1 is valid for a runner: it can be pid 1 of a
  container, and its pid is only compared, never signalled. The reader never signals the group of the command itself or of its parent. A forged entry can still
  name another process of the same user with its correct start time; the forger could kill that process directly, so
  this grants nothing new. Termination is explicit and names each pid.
  *Amendment 2026-12-22 (owner):* this replaces "It refuses a pid below 2" for every line, which would have refused
  the record of a runner that is pid 1 of its container.
- `EPERM` is reported as `unverifiable`. There is no privilege escalation.

### 7. Resume (Q4)

`runs resume` gets read-only preconditions, checked under the run lock before anything is appended. The runner and
the processes are checked separately, over every segment:

| Finding | Resume |
| --- | --- |
| a runner is `alive` | refused with `E_RESUME_RUNNER_ALIVE`: wait for that runner or stop it. This does not depend on Q4 |
| an entry is `confirmed`, whatever its runner's state | refused with `E_RESUME_ORPHAN_ALIVE` and the command to run (Q4) |
| `leader_gone`, `unidentified` or `unverifiable` (entry or runner), an incomplete record of this boot, or no record | proceeds with a warning that names the finding |
| `other_boot` | proceeds; the processes ended with that boot |
| `gone` | proceeds |

The warned cases do not refuse because the operator could not clear them by command: a run whose container was
replaced would stay blocked until a reboot. The remaining risk is a runner that lost its log and is still alive in
another pid namespace; the warning says so. Resume itself never terminates a process.

A resumed run closes a torn last line with a newline, appends a new `runner` line and continues the entry numbers.

This adds two refusals to those of ADR-0070 and changes none. Task O6 adds the text to
`docs/features/F3.3-resume-recovery.md`. D2 and D4 stay with F3.3 task T7. This ADR adds no file or field to
`resume.json` or `values/`, and needs no `--resumable`: the record exists for every stored run, because a crash is
not announced.

### 8. Prune, Windows and other platforms

- **Prune:** no change. The file goes with its run directory. An interrupted run is never pruned, so its record
  stays; after a reboot it reads `other_boot`.
- **Windows:** no file is written. The Job Object already ends the children with the runner. `runs orphans` says so
  and exits 0. Resume on Windows therefore cannot see a runner that is alive after a log failure. That gap belongs to
  F3.4a and must be closed before resume is offered on Windows, for example with a second lock file that a runner
  holds until it exits. (The amendment of 2026-12-31 below closes it that way.)
- **Other Unix systems:** a process has no readable identity, so runners and entries are `unverifiable` and
  nothing is signalled.

## Alternatives considered

### Terminate or report

**A. Report by default, terminate by explicit command (recommended).** The operator sees what would be stopped, and a
wrong classification costs a line of text. An agent that is still working is not lost by surprise. Cost: an orphan
runs until somebody acts.

**B. Report only.** No code path signals a foreign process, which is the smallest risk. Cost: the operator copies a
pid into `kill`, without the reuse check, the grace or the verification. D3 allows it.

**C. Terminate automatically at `serve` start or resume.** Closest to Windows, and nothing is left behind. Cost: a
read or start command kills processes; every classification error becomes a killed program; several stores and
versions may share a machine. Not recommended for v1; it can be added on top of A.

### Where the record lives

**An event (`process_started` with pid and start time).** One durable log, visible in the trace. Cost: an event schema
bump that competes with schema 21 of PR #398; machine-local pids in exports, the API and the desktop forever; an
fsync per process; and the start window stays open. Rejected.

**A store-wide or per-user file.** One file to scan at start. Cost: shared by concurrent runners, so it needs its own
lock and cleanup, and it is not removed with the run. Rejected.

### Preventing orphans instead of recording them

**A supervisor process per child** that leads the group and kills it when a pipe from the runner closes. It would give
Unix the Windows behaviour and close the start window. Cost: a second process and new exit-status, signal and
start-error semantics for every node, and it can itself be killed. It changes the process model for everything to
improve a rare case. Rejected for v1; the best next step if the record proves insufficient.

**`PR_SET_PDEATHSIG`.** Linux only, reaches only the direct child, and is tied to the parent *thread*, which Go moves.
Rejected.

### Proving ownership with an environment marker

A random token in the child's environment, inherited by descendants, could turn `leader_gone` into proof. Cost: it
puts a new variable into every untrusted child, a child can remove or copy it, and reading another process's
environment also reads its secrets. Rejected.

## Consequences

### Positive

- After a crash the operator learns which processes of a run are still alive, and can stop them safely.
- The unprovable cases are named states instead of guesses.
- A run cannot be resumed next to its own runner that lost the log (Linux and macOS, same pid namespace).
- No event schema, graph, API or new dependency.

### Negative / trade-offs

- Up to three small writes per owned process, one group check after each Shell process, and one more file in the run
  directory while a run is live.
- After a log failure, a failed record write or the size cap, processes run unrecorded. A crash after that can leave
  orphans that no report lists; the record is marked incomplete where the disk allows it.
- `leader_gone` groups are reported, not stopped. This case is realistic: a leader that writes to its closed pipe
  dies of SIGPIPE while a quiet child lives on.
- A Shell node that leaves a background child on purpose keeps its record. The child is reported as `leader_gone`
  once the run is over, and the `serve` line counts it as unproven until it exits or the machine restarts.
- macOS behaviour is not proven until O1 runs on macOS.

## Compatibility and migration

Additive. `store_format` stays 1. Older binaries ignore the file, as they ignore any other file in a run directory.
Runs written before this change have no record; the report says "no process record" for an interrupted one, and
resume warns. Event schema, graphs, exports and API answers are unchanged; `runs show --json` gains one optional
member.

## Validation

The task list and tests are in `docs/features/F3.4-cancellation-and-timeouts.md`, "Plan for D3". No test sleeps to
synchronise; a timeout is only a hang guard.

- **Classification** is a pure function over a fake process table: every row of both tables of decision 3, a reused
  pid, a reused group, a zombie leader, a zombie runner, another boot and another namespace.
- **A runner without its log:** the event log of a CLI run fails while a node waits on a FIFO. The run goes on, the
  record is no longer written, `--terminate` signals nothing and resume is refused, both with the log byte-identical.
- **A clean run leaves no file,** including one with only Shell nodes.
- **The start window:** a helper kills itself with SIGKILL from a test seam between start and `started`; the reader
  must see `unidentified`.
- **`kill -9` of the built CLI:** a node starts a child and a grandchild that ignore SIGTERM. Both hold the write end
  of a FIFO and announce themselves through `--watch`. The test kills the CLI, waits for it, sees `confirmed`, runs
  `--terminate`, and reads end-of-file on the FIFO, which proves that every holder is gone.
- **Leader gone:** on Linux the test process becomes a child subreaper, releases the leader through a second FIFO and
  reaps it with `wait4`. Without this the leader may be a zombie or gone, depending on the host's init.
- **Never signal a stranger:** a live helper of the test with a falsified start time in the record must still answer
  on its pipe after `--terminate`.

## Owner questions (answered)

The owner accepted the recommended option of every question on 2026-12-22: Q1-Q5 = A.

1. **Q1 - Terminate or report?** A: report by default, terminate with `runs orphans RUN_ID --terminate`. B: report
   only. C: terminate automatically at `serve` start and resume. **Recommendation: A.**
2. **Q2 - Where does the record live?** A: the private file `processes.jsonl` in the run directory. B: an event.
   **Recommendation: A.**
3. **Q3 - What about a group whose leader is gone?** A: report only. B: allow termination with a second explicit
   flag, accepting that the group may belong to another program. **Recommendation: A.**
4. **Q4 - May a run be resumed while a confirmed orphan is alive?** A: no, refuse with `E_RESUME_ORPHAN_ALIVE`.
   B: yes, with a warning. A recorded runner that is itself alive refuses the resume under both answers.
   **Recommendation: A.**
5. **Q5 - Which processes are recorded?** A: Shell, agent CLIs, command Gates and the mutating Git helpers of
   worktree isolation. B: the same without Git helpers, which narrows D3. **Recommendation: A.**

## Amendment 2026-12-31: a live runner on Windows

**Status:** accepted (owner, 2027-01-01, #716 D1 = A). Not implemented. The owner decided on 2026-12-31 (#742 D1) that
resume must work on Windows before Phase 3 ends, so this blocks the exit. With it the owner accepted:

- a second lock file, held until the process ends (A1, A2), and a missing lock file is refused (A3);
- a closed console window pauses the run, which can then be resumed; switched on only together with resume (A8, W-R4);
- a resume of a run history on a network drive is refused (A6).

**Rule:** on Windows a runner holds `<store>/<run_id>/runner.lock` from before the first event until nothing of the run
can be running in it any more. A resume starts only when it holds that lock itself.

Each statement about Windows says where it comes from: **[code]**, **[test]** (a Windows test in this repository),
**[doc]** (a page of Microsoft's documentation, listed under "Sources"), or **[assumed]** with the test that must confirm
it. Nothing here was run on Windows for this amendment.

### A1. The file and the lock

- `runner.lock` is an empty regular file beside `run.lock`. Only Windows writes it. Linux and macOS keep
  `processes.jsonl` and do not change; `processes.jsonl` is still not written on Windows.
- It is opened for reading and writing with the share mode of Go's `os.OpenFile`: read and write, not delete
  **[code]** (Go 1.26 `syscall.Open`). While the handle is open nobody can delete, rename or replace the file **[doc 2]**.
- The lock is `LockFileEx`, exclusive, on byte 0, as for `run.lock` (`internal/store/lock_windows.go`). A range beyond
  the end of the file can be locked; a second handle conflicts, also in the same process **[doc 1]**.
- A child does not get the lock: Go opens the handle as not inheritable and passes only listed handles **[code]**, and
  an inherited handle would give no access to the range **[doc 1]**.
- The system releases the lock when the process ends, but not necessarily at once **[doc 1]**. A runner that ends by
  itself therefore unlocks explicitly, and a taker tries for at most 2 s (100 attempts, 20 ms apart, the existing
  `defaultLockRetry`, with an injected pause) before it says that the lock is held.
- **Whoever keeps the lock keeps a reference to its file.** Go closes an `os.File` that nothing refers to any more, by a
  finalizer **[code]** (Go 1.26 `os/file_windows.go`), and closing it frees the lock. `serve` drops the writer of a run
  when the run ends. A lock that is kept "until the process exits" must therefore be held by an object that stays reachable
  for the whole life of the process, in `run` and in `serve`. `TestWindowsAKeptRunnerLockSurvivesAGarbageCollection`
  drops the writer, forces a collection, waits until the finalizer of a probe object has run, and finds the lock held.
- The order is always `run.lock`, then `runner.lock`. Whoever holds one never waits without a limit for the other.

### A2. When it is made and when it goes

| Moment | What happens |
| --- | --- |
| Start of a stored run | created and locked right after `run.lock`, before `graph.yaml` and the log. If that fails, the run does not start, as with `run.lock` |
| The event log fails | `run.lock` is released as today, `runner.lock` is **kept**. This is the gap of decision 8 |
| The run ends in this process | released when every process of the run was seen gone. Otherwise kept until the process exits, by a reference that lives as long (A1) |
| The runner dies | released by the system |
| Resume | taken by the check, held through the run, released like that of a first runner. A refusal releases it |
| Afterwards | the file stays, unlocked. Only the deletion of the run directory removes it |

- It is never deleted alone: a missing file has a meaning of its own (A3).
- "Every process was seen gone" needs a count. On Windows the record of decision 1 therefore counts its entries in
  memory and asks each Job Object once more at the end, with no file and no notice. A closed or empty job counts as
  gone, a job that cannot be queried does not (`Tree.active`) **[code]**. This replaces what
  `TestWindowsRunHasNoProcessRecord` says about entries; that no file is written stays.
- **`serve`** holds one `runner.lock` per run, not one for itself. After a run has ended with nothing left, it can be
  resumed while that `serve` lives, as on Linux. A run that left something, such as an executor that ignored its
  cancel (ADR-0061) or a background child of a Shell node, stays locked until `serve` exits, which ends its jobs.

### A3. What a resume concludes

Checked under `run.lock`, before anything is appended. Every refusal leaves the log byte-identical.

| `runner.lock` | Conclusion | Resume |
| --- | --- | --- |
| held after 2 s | a runner, or a process that it owns, is alive | refused, `E_RESUME_RUNNER_ALIVE`, without a pid: the lock does not name its holder |
| free | the runner is over | proceeds, holding it. No `record_not_kept` warning |
| missing | unknown: the run is from an older build or another system, or the file was lost | refused with the new `E_RESUME_RUNNER_UNKNOWN`. A resume that only finishes the run proceeds with the warning `record_not_kept` and creates the file |
| not a regular file, or cannot be opened (denied, or opened without sharing by another program) after 2 s | unknown | refused with the cause; the operator repairs it and tries again. Exit code as for any refusal without a code of its own |

- **Missing is refused, not only warned about** as on Linux (decision 7). It is the stricter choice. On Linux a warning replaces a refusal that a new container would make permanent. On Windows no
  resume was ever offered, so runs without the file lose nothing that worked. They stay `interrupted`.
- **A copied store.** The copy of an unlocked file is free, so a resume from the copy sees no runner of the original.
  `run.lock` has the same limit. Using one store from two places at once stays unsupported (decision 3).
- **A stranger that locks the file** makes the resume refuse. That is the safe side.
- **WSL.** A Linux runner writes no `runner.lock`, so a Windows resume of its run is refused as "missing".

### A4. Processes that outlive the runner

The jobs have `KILL_ON_JOB_CLOSE` and allow no breakaway **[code]**; closing the last handle ends every process in them
**[doc 4]**, and a killed runner leaves neither child nor grandchild **[test]** `TestWindowsRunnerCrashKillsTree`. Three
cases remain:

- **A short overlap.** Windows closes all handles of a dying process **[doc 3]**, but documents no order. The lock can be
  free a moment before the last child is gone. **[assumed]**
  `TestWindowsKilledRunnerFreesItsLockAndLeavesNoNodeProcess` requires all of them to be gone within the existing 1 s
  bound of a forced stop after the lock was taken. A test cannot prove that no overlap exists. If it fails, resume is
  not enabled and this amendment is reopened.
- **A child that never ran.** A child starts suspended and is resumed only once it is in the job **[code]**. A crash in
  between leaves a suspended process outside the job. It executes nothing **[doc 5]**, but keeps its working directory
  from being deleted **[doc 6]**. **[assumed]** `TestWindowsCrashBeforeAdoptionLeavesOnlyASuspendedChild`.
- **A process outside the job**, for example one started through WMI (`Win32_Process.Create`) **[doc 4]**, a service or a
  scheduled task. It is not seen, like a `setsid` descendant on Unix (decision 3). The documentation says so.

No resume ends a process, and there is nothing for `runs orphans --terminate` to do.

### A5. Races

- **Two resumes.** `run.lock` admits one; the other gets `E_RESUME_LOCKED`. The winner keeps both locks.
- **A resume and a start.** A start needs a new run ID and refuses an existing directory **[code]**. While a run is being
  created, its log has no event, so a resume is refused as for any log without events.
- **A resume and a runner that is just ending.** The runner holds `runner.lock` until it is done, so the resume waits up
  to 2 s and then refuses, or proceeds. The runner writes nothing after it has released the lock.
- **A resume and a reader.** `runs show`, `runs orphans` and `runs worktrees` probe with a shared lock for a moment; the
  retry absorbs that.

### A6. Where the store may lie

`LockFileEx` works over SMB **[doc 1]**, but the release after a lost client depends on the server, and ADR-0027 does not
support such stores. A resume on Windows is refused when the canonical path of the store is a network path
(`canonpath.IsNetwork`; a mapped drive resolves to its share). A start with `--resumable` there prints one warning line
and runs. That a mapped drive and `\\localhost\C$` are both caught is **[assumed]**
`TestWindowsResumeRefusesAStoreOnANetworkShare`.

### A7. Prune, summary and reports

- **Status and `summary.json`** do not change. `run.lock` alone decides between `running` and `interrupted` (ADR-0027),
  so a runner without its log still reads `interrupted`.
- **`runs prune`** takes `run.lock`, then tries `runner.lock` once. Held: the run is skipped, because the deletion would
  stop halfway at the open file. Missing: it goes on, so finished runs of older builds are still pruned. Both locks are
  released before the deletion, as today.
- **`runs orphans` and `runs show`** report the existing state `runner_alive` when `run.lock` is free and `runner.lock`
  is held, and `job_object` otherwise. No state is added.
- An older build ignores the file. It refuses to resume on Windows anyway.

### A8. A closed console and a sign-out

This changes the last item of ADR-0091 decision 8, whose reason was that Windows has no resume. It is switched on together
with resume (W-R4), not before: `run --resumable` is accepted on Windows today (`cmd/tarmind/resumable.go` has no platform
check) while `runs resume` is refused, so a run suspended earlier would stay `interrupted` with no way to go on. Until then a
closed console cancels the run, as today.

- Closing the console window sends `CTRL_CLOSE_EVENT` to every process attached to it, and the process is ended after
  5 s **[doc 7]**. Go delivers it as SIGTERM **[code]**. Nothing else gives a Go process SIGTERM on Windows, so there
  **SIGTERM is treated as a hangup**: a resumable run is suspended (`run_interrupted`, reason `hangup`, no new schema
  number), any other run is cancelled as today. Like SIGHUP, it never shortens the grace. Ctrl+C and Ctrl+Break stay a
  deliberate cancel.
- The event is written first, so a run whose 5 s run out before its nodes have stopped is still `interrupted`; its
  processes end with the jobs.
- **The nodes get the event too**, because they share the console. One can die of it before the runner has seen its own
  signal, and would then count as failed, which ends the run. So, for a resumable run on Windows, a process that ends
  with exit code `0xC000013A` is judged only after waiting up to 250 ms for the signal (the wait of ADR-0091 decision 8).
  If it comes, the node was stopped and is uncertain. **[assumed]**, exit code and order:
  `TestWindowsClosedConsoleDoesNotFailTheRunningNode`.
- The end of the input at a closed console must not decide a waiting approval. **[assumed]**
  `TestWindowsClosedConsoleLeavesAWaitingApprovalUndecided`.
- **Sign-out, restart and shutdown stay uncertain.** The documentation says that interactive programs are ended at
  sign-out and do not get `CTRL_LOGOFF_EVENT` or `CTRL_SHUTDOWN_EVENT` **[doc 7]**. Tarmind then sees nothing, and the run
  reads `interrupted` as after a crash. If the event does arrive, the hangup rule applies. Either way the run can be
  resumed and an unfinished node needs `--retry`. CI cannot sign out; one manual run is recorded in `docs/validation/`.
- After a power loss the store directory entry is not guaranteed on Windows (`syncDir` does nothing there) **[code]**.

### A9. The refusal that is lifted

`errResumeWindows` goes from `runs resume` and from `POST /runs/{id}/resume`, and `GET /runs/{id}` answers
`resume.available` on Windows by the launch manifest, as elsewhere. The reason `unsupported_platform` stays in the API
contract, but Windows no longer gives it. The desktop shows its Resume button from that answer, enables "Make runs
resumable" and passes `--resumable` on Windows, and explains `E_RESUME_RUNNER_UNKNOWN`. The hangup rule of A8 is switched
on at the same time. All of this is **one last step**,
after the tests of W-R1 to W-R3 have passed on a Windows runner. Agent nodes stay refused on Windows (ADR-0060 decision
9); a run with isolated units can be resumed there once isolation works (#700, #701).

### Alternatives considered

- **B of #716: no resume on Windows in Phase 3.** No work and no new risk. Contradicts #742 D1.
- **`processes.jsonl` on Windows, with pid and creation time.** One mechanism for all systems, and the refusal could name
  a pid. It needs a new identity reader, and a record that failed to be written says nothing. The lock cannot be stale and
  cannot be taken for another process.
- **A second byte range of `run.lock`.** No new file. But the handle would have to outlive the release of byte 0, every
  reader and `runs prune` of older builds would meet a file that looks free and cannot be deleted, and a run from an
  older build could not be told from one whose runner is over.
- **A named mutex or a named Job Object.** Not tied to the store, visible per session or per machine, and any program can
  take the name first.

### Consequences

- A resume on Windows cannot start beside a runner of the same store that lost its log.
- One more empty file per run. A run that cannot create it does not start.
- Runs stored on Windows before this change cannot be resumed.
- A `serve` that keeps a leftover process keeps that run from being resumed until it exits. The operator sees
  `runner_alive`, without a pid.
- Closing the window of a resumable run now keeps it, where it was cancelled before.

### Plan

| Step | Change | Depends on |
| --- | --- | --- |
| W-R1 | `internal/store`: create, hold, release and probe `runner.lock`; reopen; prune; the in-memory count | - |
| W-R2 | Planner facts, `E_RESUME_RUNNER_UNKNOWN`, the reports, the network check, `runs worktrees` can ask the store. The Windows refusal stays | W-R1 |
| W-R3 | A closed console suspends a resumable run: built and tested, but not switched on | W-R1 |
| W-R4 | Lift the refusal in the command, the route and the desktop, and switch on W-R3, in one change | W-R1 to W-R3 green on Windows |
| W-R5 | Resume of isolated units on Windows; the manual sign-out record | W-R4, #700, #701 |

### Tests that must pass on a Windows runner

A skip counts as a failure. `internal/store/runnerlock_windows_test.go` (W-R1):

- `TestWindowsRunnerLockIsHeldFromBeforeTheFirstEventUntilClose`
- `TestWindowsAFailedLogKeepsTheRunnerLock`
- `TestWindowsAKeptRunnerLockSurvivesAGarbageCollection`
- `TestWindowsRunnerLockRefusesASecondHandleOfTheSameProcess`
- `TestWindowsAHeldRunnerLockCannotBeDeletedOrReplaced`
- `TestWindowsCloseKeepsTheRunnerLockWhileAProcessMayBeLeft`
- `TestWindowsReopenRefusesWhileTheRunnerLockIsHeld`
- `TestWindowsReopenReportsAMissingRunnerLock`
- `TestWindowsReopenRefusesARunnerLockItCannotOpen` (opened without sharing, a directory, a junction)
- `TestWindowsAReaderOnlyDelaysAReopen`
- `TestWindowsOfTwoReopensOneHoldsTheRun`
- `TestWindowsPruneSkipsARunWhoseRunnerLockIsHeld`
- `TestWindowsPruneRemovesAFinishedRunWithoutARunnerLock`

`internal/proctree/proctree_windows_test.go` (W-R1): `TestWindowsCrashBeforeAdoptionLeavesOnlyASuspendedChild`.

`cmd/tarmind/resume_windows_test.go` (W-R2; those that finish a resume run with the platform check injected until W-R4):

- `TestWindowsKilledRunnerFreesItsLockAndLeavesNoNodeProcess`
- `TestWindowsResumeFinishesARunWhoseRunnerWasKilled` (the finished node ran once, the unfinished one needs `--retry`)
- `TestWindowsResumeIsRefusedWhileARunnerWithoutItsLogIsAlive` (log unchanged; it proceeds after that runner ended)
- `TestWindowsOfTwoResumesOneIsRefused`
- `TestWindowsResumeOfARunWithoutARunnerLock` (refused; one that only finishes the run proceeds)
- `TestWindowsResumeRefusesAStoreOnANetworkShare`
- `TestWindowsServeReleasesTheRunnerLockOfAnEndedRun`
- `TestWindowsOrphansReportsALiveRunner`

`cmd/tarmind/console_windows_test.go` (W-R3, with the rule switched on by the test until W-R4). `ClosePseudoConsole` sends
the real `CTRL_CLOSE_EVENT` **[doc 8]**:

- `TestWindowsClosedConsoleInterruptsAResumableRun`
- `TestWindowsClosedConsoleCancelsARunThatIsNotResumable`
- `TestWindowsClosedConsoleDoesNotFailTheRunningNode`
- `TestWindowsClosedConsoleLeavesAWaitingApprovalUndecided`
- `TestWindowsCtrlBreakStillCancelsAResumableRun`

W-R4: `TestWindowsResumeCommandIsOffered`, `TestWindowsResumeRouteFinishesARunWhoseServeWasKilled` and
`TestWindowsRunDetailOffersAResume` in `cmd/tarmind`, and the vitest cases of F3.3a-AC2, AC3 and AC9 for `windows`.
W-R5: `TestWindowsResumeRetriesOnlyTheUncertainIsolatedUnit`.

### Sources

Microsoft Learn, read on 2026-12-31:

1. "LockFileEx function (fileapi.h)"
2. "CreateFileW function (fileapi.h)", `dwShareMode`
3. "Terminating a Process"
4. "Job Objects"
5. "Process Creation Flags", `CREATE_SUSPENDED`
6. "SetCurrentDirectory function (winbase.h)", note in Remarks
7. "HandlerRoutine callback function"
8. "ClosePseudoConsole function"
