# ADR-0059 - Process liveness is judged per thread (amends ADR-0028)

**Status:** accepted (owner, 2026-12-02, #278 D1=A)
**Date:** 2026-12-02

Amends [ADR-0028](0028-cancel-timeout-reasons-and-process-ownership.md),
decision 3 ("verify empty").

## Context

ADR-0028 makes every owned child follow one termination contract: request,
bounded grace, force, verify empty. "Empty" needs a liveness rule. A zombie
cannot run, so since #142 `internal/proctree` counts a group member that is a
zombie as not live; otherwise an unreaped zombie would keep a tree "non-empty"
forever in containers whose init does not reap.

On Linux the implementation read the member's state from `/proc/<pid>/stat`.
That file describes the **main thread** only. A process that ignores `SIGTERM`
and then ends only its main thread (`pthread_exit`, or a raw `exit` syscall on
that thread) shows `Z` there while its other threads keep running. #278
reproduced it: `Terminate` returned `already_exited`, sent no signal, and the
process kept working. In `internal/shell` the node's cancellation then hung,
because `wait4` returns only when the whole process has exited. A process the
runtime owns survived cancellation: the F3.4 guarantee and the process
termination trust boundary were broken. ADR-0028 never stated the assumption
"a zombie main thread means the whole process is dead".

## Decision

1. **Rule.** A group member is alive while any of its threads (Linux tasks) is
   not a zombie. It is dead only when every thread is a zombie or the process is
   gone. `Terminate` keeps waiting, and escalates to `SIGKILL` after the grace,
   while any member is alive by this rule; `already_exited` is reported only
   when no member is alive by this rule.
2. **Doubt fails toward "alive", never toward "dead".** Being wrong toward
   "alive" costs at most the grace and a `SIGKILL` to our own group; being wrong
   toward "dead" leaves an owned process running.
3. **Linux.** `/proc/<pid>/stat` is read first. If it is not `Z` the member is
   alive. If it is `Z`, `/proc/<pid>/task/*/stat` is read: any task not in `Z`
   makes the member alive. A task listed but gone when its `stat` is read has
   exited. Any other read failure (task list or a task's `stat`) counts as alive,
   unless the process's own `/proc/<pid>` entry is provably gone (reaped).
   Signals are still sent only to the owned process group (`kill(-pgid, sig)`);
   a process-directed signal reaches a live thread even when the main thread is
   a zombie, and `SIGKILL` ends every thread.
4. **macOS and other Unix without `/proc`.** `proctree` does not infer an empty
   group from process state there at all: `countLiveGroup` answers "at least one
   live member", so the group is empty only on `ESRCH` from `kill(-pgid, 0)` or
   once the leader is reaped and its pid belongs to a stranger. Both mean the
   process exited as a whole. On Darwin a process becomes a zombie (`SZOMB`)
   only when it exits as a whole, and libpthread calls `exit` when the last
   thread ends, so a process whose main thread alone exited is not a zombie and
   `ps -o stat=` does not report `Z` for it. That reading follows the XNU and
   libpthread sources and `ps(1)`; it has **not been tested on macOS** in this
   change (no macOS host was available). Whatever `ps` prints, the rule keeps the
   safe direction: only `Z` counts as dead, and a failed lookup is re-probed with
   `kill(pid, 0)`.
5. **Test helper.** `testenv.ProcessAlive` applies the same rule. The #279 race
   fix stays: an unknown state (including an unreadable task list) is decided by
   a second `kill(pid, 0)`, where `ESRCH` means gone.

## Alternatives considered

### Keep the main thread's state as the process state

Pros:

- One file read per member.

Cons:

- A process the runtime owns can survive cancellation without any signal (#278).
  Rejected.

### `/proc/<pid>/status` `Threads:` count

Pros:

- One file per member.

Cons:

- A process that exited as a whole but is not reaped still reports one thread,
  so the count cannot tell "all threads zombie" from "one live thread" without
  the per-task states anyway.

### Treat every zombie leader as alive until it is reaped

Pros:

- No per-thread reads.

Cons:

- Reverts #142: an orphan zombie under an init that does not reap keeps the
  tree "non-empty", forcing a `SIGKILL` and a `LeakError` for a process that
  cannot run.

## Consequences

### Positive

- A process whose main thread exited is signalled and, if it ignores `SIGTERM`,
  killed after the grace; Shell cancellation returns within the bounded
  shutdown.
- The liveness assumption is written down for every platform.

### Negative / trade-offs

- On Linux a zombie leader costs one directory read and one file read per task
  on each poll (5 ms) while the tree is non-empty.
- macOS behaviour is argued from sources, not tested here.

## Compatibility and migration

No event, graph, API or storage change. `process_terminated` keeps its methods;
a run that used to report `already_exited` for such a process now reports
`forced` (or `graceful`). No migration.

## Validation

- `internal/proctree/thread_linux_test.go::TestTerminateKillsAProcessWhoseMainThreadExited`
  and `internal/shell/executor_linux_test.go::TestExecuteCancellationKillsAProcessWhoseMainThreadExited`
  use a helper that ignores `SIGTERM` and ends only its main thread; both fail
  on the previous rule and pass with this one.
- `internal/testenv/alive_linux_test.go::TestProcessAliveSeesAProcessWhoseMainThreadExited`.
- Unit tests over fake `/proc` task trees cover "another thread runs", "all
  zombie", "thread vanished" and "unreadable" (fails toward alive).
