# ADR-0059 - Process liveness is judged per thread (amends ADR-0028)

**Status:** accepted (owner, 2026-12-02, #278 D1=A)
**Date:** 2026-12-02
**Amended:** 2026-12-22 by the owner (#412 D1 = A): `Terminate` reports a group as gone only with proof. The
owner accepted two additions with their limitations the same day (#412, review of PR #429); see "Amendment
2026-12-22" at the end.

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

## Amendment 2026-12-22 (#412, owner decision D1 = A)

**Problem.** The rule above says when one member is dead, not how all members are found. `Terminate` accepted one
scan of `/proc` that skipped what it could not read. A member that forked and exited during the scan hid its child, and a
`/proc` of another pid namespace or mounted with `hidepid` hid members altogether. `Terminate` then reported
`already_exited` or `graceful` while a member was running.

**Decided by the owner (D1 = A).** On Linux:

1. Without a kernel answer (`ESRCH`, or a stranger with the pid of the reaped leader), `already_exited` and `graceful`
   need the proof that ADR-0083 introduced for `Tree.Empty`: a complete listing in which nothing was forked meanwhile.
2. In doubt `Terminate` keeps signalling: SIGTERM, the grace, SIGKILL. What is not proven empty 1 s after SIGKILL is a
   leak.

**Decided by the owner on 2026-12-22, separately from D1, after the review of PR #429 (option A for both).** The proof
of point 1 fails while other programs keep forking, so points 1 and 2 alone reported some groups of only zombies as
leaks on a busy host. Points 3 and 4 were added for that, and their limitations are accepted.

3. After SIGKILL was sent to the group, a complete listing without a live member is accepted as proof even if other
   programs keep forking. The kernel adds a child to a group under the same lock that a group signal takes, and gives up
   the fork if the parent has a fatal signal pending, so no member that got the signal can add another one.
   *Accepted limitation:* `kill` succeeds when it reached at least one member. A member that we may not signal (it became
   another user and the runner has no `CAP_KILL`) is not stopped. If it keeps forking a successor and exiting, the
   listing routinely misses it, and `Terminate` reports success while a member runs: 15 of 15 rounds in the review
   and again in a repetition, with the old code too.
4. If complete listings show no live member for 100 ms and only forks cannot be ruled out, the rest of the grace is
   skipped and SIGKILL is sent. If the next listing shows no live member, the outcome is `graceful`.
   *Accepted limitation:* a cleanup in which each step forks the next one and exits within about 1 ms looks the same. It is
   killed before its grace is over and reported as `graceful`: 19 of 20 rounds in the review,
   20 of 20 in a repetition. The old code did not wait for it either (20 of 20): it reported `graceful` and left it
   running.

**Consequences.**

- Where `/proc` belongs to another pid namespace or may hide processes, a group of only unreaped zombies ends as a
  leak, after the full grace, instead of `already_exited`. This also applies to the sweep after a normal exit of an
  agent CLI, a command Gate or a Git helper, whose result is then a shutdown failure. It needs a zombie that nobody
  reaps; a group that is gone is still recognised everywhere.
- On a readable `/proc` such a group may be reported as `graceful` instead of `already_exited` while other programs keep
  forking, or where `/proc/loadavg` is emulated (lxcfs). It is not a leak.
- A cancel or deadline may arrive after the leader of a Shell node or an agent CLI has exited with success and before its
  output is drained. `Outcome.LeaderEnded` keeps such a node successful although the method is `graceful`: it is true
  only if the first look, before any signal, showed no live member and the leader itself had certainly ended. A child
  that traps SIGTERM and exits 0 stays cancelled. The field is internal and in no event.
- `Tree.Empty` and the owned-process record do not use point 3.
- macOS and other Unix systems are unchanged (decision 4). `countLiveGroup`, named there, no longer exists; a listing
  still proves nothing on those systems.
- No event, graph, API or storage change.
