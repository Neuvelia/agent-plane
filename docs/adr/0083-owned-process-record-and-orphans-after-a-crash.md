# ADR-0083 - Owned-process record and orphans after a runner crash

**Status:** proposed
**Date:** 2026-12-22
**Features:** F3.4 (#190), durable criterion D3
**Extends:** [ADR-0027](0027-durable-run-state.md) (one more non-authoritative file in the run directory) and
[ADR-0028](0028-cancel-timeout-reasons-and-process-ownership.md) (termination of a process group this process did
not start)
**Builds on:** [ADR-0059](0059-process-liveness-judged-per-thread.md) (liveness per thread),
[ADR-0070](0070-resume-and-recovery-semantics.md) (resume), [ADR-0079](0079-loopback-api-cancel-route.md)
(no route addresses a process)

Nothing here is implemented. No code is written until the owner accepts this ADR and answers the questions at the
end. Product name: Tarmind (in code today: agentplane).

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
| The run lock is released by the OS when the runner dies. It is also released when the log can no longer be written, while the runner is alive and still stopping its children. | `internal/store/lock.go:19-24`, `internal/store/store.go:230-238` |
| `runs prune` never deletes an unterminated run. | `internal/store/prune.go:14-19` |
| `serve` builds its agent adapters once and shares them between runs; the Shell executor is built per run. | `cmd/agentplane/serveadapters.go:80-89`, `cmd/agentplane/serve.go:257`, `:305-307` |
| Mutating Git helpers of worktree isolation may run for up to 10 minutes; that bound is enforced by the runner, so it dies with it. | `internal/worktree/worktree.go:18`, `internal/gitstate/run.go:85` |

An orphan matters beyond tidiness. F3.3 will let an operator retry an uncertain node; if the first process is still
alive, two processes write the same workspace.

The hard part is not finding a process but proving it is ours. A pid and a process group id are reused, and a
wrong guess kills an unrelated program of the user.

## Decision

The recommended decision. Points marked (Qn) depend on an owner question.

### 1. A private file in the run directory, not an event (Q2)

Each stored run may have `<store>/<run_id>/processes.jsonl`: mode 0600 in the 0700 run directory, append-only, one
writer (the holder of the run lock). It is a crash aid about one machine. It is never authoritative run state: no
node or run state is derived from it, and deleting it changes nothing in the run. ADR-0027 stands: the event log
decides, and the run lock decides liveness.

The file has these lines:

| Line | Fields | Written |
| --- | --- | --- |
| `runner` | format version, boot identity, pid namespace (Linux), runner pid and start time | once per runner process, before its first `starting` |
| `starting` | entry number, kind (`shell`, `agent`, `gate`, `git`), node id | before the process is started |
| `started` | entry number, pid, start time | after the start, before the runner reaps the child |
| `ended` | entry number | when the start failed, or the group was seen empty |
| `resolved` | entry number, outcome | by the command of decision 5 |

- It is created with the first owned process, so a run without processes has none.
- When the run's writer closes normally and every entry is ended or resolved, the file is removed. A file that
  exists therefore means "something may be left".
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

- `starting` is written first. If that write fails, the process is not started and the node fails with a start
  error. The same disk holds the event log, which has the same rule.
- A crash between the start and `started` leaves an entry without an identity. It is reported as `unidentified`:
  "a process may have been started and cannot be identified". It is never silent and never signalled.
- If the identity cannot be read or `started` cannot be written, the healthy child is **not** killed. The entry
  stays `unidentified`.
- A missing `ended` is harmless; decision 3 checks the identity anyway.

### 3. Identity, and what counts as proof

An entry is compared with the machine only if the boot identity and, on Linux, the pid namespace match.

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

Two kernel facts carry the proof, both checked on Linux 6.18 while writing this ADR: a zombie leader still shows
its start time, and a pid is not handed out again while a process group with that number still has a member.

| State | Condition | Signalled? |
| --- | --- | --- |
| `confirmed` | the recorded pid exists with the recorded start time and still leads its own group, and the group has a live member (ADR-0059); the leader itself may be a zombie | only by decision 5 |
| `leader_gone` | the leader no longer exists, but a group with that number has live members | never (Q3) |
| `gone` | no live member; or the pid now belongs to a process with another start time, which proves the old group had emptied | no |
| `other_boot` | the boot identity differs (a reboot, or a store from another machine) | never |
| `unidentified` | `starting` without `started` or `ended` | never |
| `unverifiable` | another pid namespace, an unreadable value, a malformed line, an unknown format version, or anything no other row describes | never |

**Surviving descendants.** While the leader exists, the whole group is ours, because a group's id cannot be reused
while it has members. Once the leader is gone, the group is either our descendants or, if ours emptied and the
number was reused by a leader that has also exited, a stranger's. The start times of the members cannot tell these
apart, so the state is `leader_gone` and it is reported only. A descendant that left the group (`setsid`) stays out
of scope, as in ADR-0010 and F3.4.

### 4. Who reads the record, and when

Reading never signals anything and never writes.

- **`agentplane runs orphans [RUN_ID] [--store-dir DIR] [--json]`** (new) reports entries that are not resolved,
  ended or gone, for one run or for every run in the store.
- **`runs show`** adds the same report for that run, on stderr in human output and as an additive `processes`
  member with `--json`. `runs list` is unchanged.
- **`serve`** checks once after its announcement, in the background like retention
  (`cmd/agentplane/serve.go:129-138`), and prints one stderr line with the number of `confirmed` orphans and the
  command to run. This is the "on next start" of D3. It scans only `processes.jsonl` files and parses no event log.
- **`agentplane run`** does not scan the store.
- **Resume (Q4):** decision 7.

An entry is a candidate only when the run lock is free **and** the recorded runner no longer exists (its own pid and
start time). The second check is needed because a live runner can release the lock after a write failure. If the
runner is alive, the report says so and nothing may be signalled.

### 5. Termination is one explicit command (Q1)

`agentplane runs orphans RUN_ID --terminate [--cancel-grace D]` stops the `confirmed` groups of one run. A run ID is
required; there is no "terminate everything".

1. Take the exclusive run lock without waiting. If it is held, exit 1 with `run_locked` and signal nothing. The
   lock is kept until the command ends, so a second command, a resume and prune cannot run at the same time. While
   it is held, readers show the run as `running`; that lasts at most the bounds below per group.
2. Classify again under the lock. Skip everything that is not `confirmed`.
3. Apply the ADR-0028 contract: SIGTERM to the group, grace (default 5 s), SIGKILL, verify empty within 1 s, with
   liveness by ADR-0059.
4. Before **every** signal, prove the group again: either the leader still matches, or a member seen in an earlier
   proven snapshot (pid and start time) is still in the group. Such a member shows that the group never emptied, so
   its number was not reused. Without that proof stop, and report `leader_gone`.
5. Append `resolved` with `graceful`, `forced`, `already_exited` or `leaked`. Exit 0 when every confirmed group is
   empty, 1 when one is not, 2 for a usage error.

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
  only a regular file (no symlink) up to 4 MiB. It refuses a pid below 2, which `kill` would read as "my own group"
  or "every process", and never signals the group of the command itself or of its parent. A forged entry can still
  name another process of the same user with its correct start time; the forger could kill that process directly, so
  this grants nothing new. Termination is explicit and names each pid.
- `EPERM` is reported as `unverifiable`. There is no privilege escalation.

### 7. Resume (Q4)

`runs resume` gets one more read-only precondition: a `confirmed` orphan of the run refuses the resume before
anything is appended, with the typed code `E_RESUME_ORPHAN_ALIVE` and the command to run. `leader_gone` and
`unidentified` print a warning and do not refuse, because the operator could never clear them by command. Resume
itself never terminates. A resumed run appends a new `runner` line and continues the entry numbers; a torn last
line is closed with a newline first.

This adds one refusal to those of ADR-0070 and changes none. The text belongs to the F3.3 spec. It is added there by task O6, after PR #392 is merged. D2 and D4 stay with F3.3
task T7. This ADR adds no file or field to `resume.json` or `values/`, and needs no `--resumable`: the record
exists for every stored run, because a crash is not announced.

### 8. Prune, Windows and other platforms

- **Prune:** no change. The file goes with its run directory. An interrupted run is never pruned, so its record
  stays; after a reboot it reads `other_boot`.
- **Windows:** no file is written. The Job Object already ends the children with the runner. `runs orphans` says so
  and exits 0.
- **Other Unix systems:** a process has no readable identity, so entries are `unverifiable` and never signalled.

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
- No event schema, graph, API or new dependency.

### Negative / trade-offs

- Three small writes per owned process, and one more file in the run directory while a run is live.
- A full disk now stops a process before it starts, not only at the next event.
- `leader_gone` groups are reported, not stopped. This case is realistic: a leader that writes to its closed pipe
  dies of SIGPIPE while a quiet child lives on.
- A Shell node that leaves a background child on purpose keeps its record, and the child is reported as
  `leader_gone` once the runner is gone. The `serve` line does not count it.
- macOS behaviour is not proven until O1 runs on macOS.

## Compatibility and migration

Additive. `store_format` stays 1. Older binaries ignore the file, as they ignore any other file in a run directory.
Runs written before this change have no record; the report says "no process record" for an interrupted one. Event
schema, graphs, exports and API answers are unchanged; `runs show --json` gains one optional member.

## Validation

The task list and tests are in `docs/features/F3.4-cancellation-and-timeouts.md`, "Plan for D3". No test sleeps to
synchronise; a timeout is only a hang guard.

- **Classification** is a pure function over a fake process table: every row of decision 3, a reused pid, a reused
  group, a zombie leader, another boot and another namespace.
- **The start window:** a helper kills itself with SIGKILL from a test seam between start and `started`; the reader
  must see `unidentified`.
- **`kill -9` of the built CLI:** a node starts a child and a grandchild that ignore SIGTERM. Both hold the write end
  of a FIFO and announce themselves through `--watch`. The test kills the CLI, waits for it, sees `confirmed`, runs
  `--terminate`, and reads end-of-file on the FIFO, which proves that every holder is gone.
- **Leader gone:** on Linux the test process becomes a child subreaper, releases the leader through a second FIFO and
  reaps it with `wait4`. Without this the leader may be a zombie or gone, depending on the host's init.
- **Never signal a stranger:** a live helper of the test with a falsified start time in the record must still answer
  on its pipe after `--terminate`.

## Owner questions

1. **Q1 - Terminate or report?** A: report by default, terminate with `runs orphans RUN_ID --terminate`. B: report
   only. C: terminate automatically at `serve` start and resume. **Recommendation: A.**
2. **Q2 - Where does the record live?** A: the private file `processes.jsonl` in the run directory. B: an event.
   **Recommendation: A.**
3. **Q3 - What about a group whose leader is gone?** A: report only. B: allow termination with a second explicit
   flag, accepting that the group may belong to another program. **Recommendation: A.**
4. **Q4 - May a run be resumed while a confirmed orphan is alive?** A: no, refuse with `E_RESUME_ORPHAN_ALIVE`.
   B: yes, with a warning. **Recommendation: A.**
5. **Q5 - Which processes are recorded?** A: Shell, agent CLIs, command Gates and the mutating Git helpers of
   worktree isolation. B: the same without Git helpers, which narrows D3. **Recommendation: A.**
