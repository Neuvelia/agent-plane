# Process tree guidance

The root `AGENTS.md` applies here. `internal/proctree` is a neutral layer: it
imports only the standard library, `golang.org/x/sys/unix` (macOS process
identity, ADR-0083; it does not import `net`) and no project package. The Windows files use
`syscall` and kernel32 through `LazyDLL`, not `golang.org/x/sys/windows`, which
imports `net` (`internal/capability` forbids `net` in its dependency closure on
every OS). Adapters that run children (Shell, Codex, Gate, `gitstate.Run`, the
capability probe) adopt it in separate changes; `internal/runtime` never imports
it and reaches Git only through `gitstate.Run`.

## Find the owner

| Concern | Start here |
| --- | --- |
| Start, Wait, idempotent Terminate, the `Prepare` hook | `proctree.go` |
| `Policy`, `Outcome`, `Method`, `LeakError` | `policy.go` |
| `WithEscalation`/`EscalationFrom`: the owner of a context ends the grace (server stop); `Policy.Under(ctx)` applies it in `gitstate.Run`, the capability probe and `cliproc.Run` | `escalate.go` |
| Unix process group, request, grace, force, verify | `proctree_unix.go` |
| Exact leaked-member count and per-thread liveness (Linux `/proc`), lower bound elsewhere | `count_linux.go`, `count_other.go` |
| Host, process identity, group members (ADR-0083 decision 3) | `identity.go`, `identity_linux.go`, `procfs_linux.go` (mounts, last process id), `identity_darwin.go`, `identity_unix.go`, `identity_other.go` |
| `ListGroups`: `GroupMembers` for many groups from one reading of the process table (ADR-0083 reports) | `groups.go`, `readGroups` in `identity_linux.go`, `identity_darwin.go` |
| `Recorder`, `RecordEntry`, `Tracker` and `Tree.Settle`: what an owned-process record is told; `Keeper`: who gets a started `Tree` to end it later | `recorder.go`, `proctree.go` |
| `TerminateRecorded`: stop a group a runner recorded, with proof before every signal (ADR-0083 decision 5) | `recorded_unix.go`, `recorded.go` (`ErrProofLost`), `recorded_other.go` |
| Refusal of a shifted time namespace by `ReadHost` | `timens_linux.go` |
| Windows Job Object ownership, CTRL_BREAK request, force, verify | `proctree_windows.go` |
| Windows kernel32 calls (job, snapshot, resume) | `job_windows.go` |
| Re-exec helper binary, tests | `helper_test.go`, `proctree_test.go`, `proctree_unix_test.go`, `thread_linux_test.go`, `terminate_linux_test.go`, `recorder_test.go`, `recorder_unix_test.go`, `identity_unix_test.go`, `identity_linux_test.go`, `fork_linux_test.go`, `released_linux_test.go`, `identity_darwin_test.go`, `recorded_test.go` (fake kernel), `recorded_unix_test.go`, `timens_linux_test.go`, `proctree_windows_test.go` |

## Preserve these contracts

- Only a tree this package created is signalled: the group id of the leader it
  started. Never look a process up by PID or name. The one exception is
  `TerminateRecorded`: a recorded group proven by ADR-0083 decisions 3 and 5. Once the group is known to be
  empty it is never signalled again, which guards group-id reuse. After the leader is reaped, a live process
  with the leader's pid is a stranger and the group is treated as gone. `signal`
  repeats that check itself, after any listing; a microsecond window between it and
  the signal remains on every Unix.
- `Start` keeps a caller's `SysProcAttr` and merges `Setpgid`. A `Prepare` hook
  runs before proctree sets its fields, so the hook cannot overwrite them. A
  preset `Pgid` is rejected.
- `TerminateRecorded` uses the sequence of `Terminate` through two hooks of
  `owner` that are nil for a tree of our own. `permit` runs right before every
  signal: the recorded leader (pid, start time, leads its group) or a witness
  (pid, start time, still in the group) must match, else `ErrProofLost` and no
  further signal. `watch` makes the members of a listing witnesses only when the
  proof still holds after the listing. A group that survives is a `LeakError` only
  while the proof holds. A failed signal ends the call. The group of the command
  and of its parent are refused (`ErrRefused`). Cancelling ctx never shortens the
  grace; only `Policy.Escalate` does. When in doubt, do not signal.
- Tests of `TerminateRecorded` that could signal a stranger under a broken guard
  use the fake kernel; a real process in such a test is one the test started. Never
  pass the test's own group to the real kernel.
- A start failure is returned unchanged (`*exec.Error`) so callers keep their
  start classification.
- `Terminate` is idempotent and safe on a nil `Tree`; its context only shortens
  the grace. A tree that is not proven empty within 1 s after SIGKILL yields
  `*LeakError`. A descendant that left the group (`setsid`) is out of
  scope.
- A member is alive while any of its threads is not a zombie (ADR-0059):
  `/proc/<pid>/stat` is the main thread only and reads `Z` after the main thread
  alone exits. Every doubt (unreadable task list or thread stat) counts as
  alive; only "every thread is a zombie" or "the process is gone" counts as dead.
  Without `/proc` the group is never reported empty from process state.
- The recorder never decides whether a child runs (ADR-0083 decision 2): its
  methods return no error. `Started` is called before the goroutine that reaps the
  child exists, so the identity is always our child's; it is not called when the
  identity cannot be read. `Ended` means a failed start or a group proven empty in
  `Terminate` or `Empty`, never an assumption. It runs at most once, on the
  goroutine of the caller that had the proof and outside every lock of the Tree;
  other callers do not wait for it. Never call `Start*`, `Terminate` or `Empty`
  while holding a lock the recorder takes.
- A `Tracker` gets `Tree.Empty` after a successful start, outside every lock.
  `Settle` sends no signal and does nothing without one, so a caller without a
  recorder pays no process-table read.
- `Empty` sends no signal and answers false in doubt. Its proof (`proven`) is ESRCH
  for the group, a reused pid of the reaped leader, or on Linux the listing below.
- `Terminate` needs the same proof before it reports `already_exited` or `graceful`
  (#412 D1 = A, ADR-0059 amendment). In doubt it keeps signalling: an unreadable, foreign or hidden
  `/proc` uses up the grace and ends as a leak, even if only zombies are left. A complete
  listing without a live member that lacks the proof only because processes may have
  been forked (`noneSeen`) ends the grace after `unseenBound`, and then SIGKILL
  decides; the outcome is still `graceful` if the next look shows nothing alive. This
  can cut short a cleanup whose steps each fork the next one and exit.
- After a SIGKILL to the group one complete listing without a live member counts as
  proof, whatever other programs fork: the argument is at `lookAfterKill`. It is
  wrong for a member that did not get the signal: `kill` succeeds when it reached one
  member, so a fork chain under another uid is reported gone while it runs. The rule
  therefore latches `gone` but not `proven`; an owned-process record must not depend
  on `gone`. Never use it before SIGKILL was sent, or when sending it failed.
- The owner accepted the last rule and the early end of the grace, with these
  limitations, on 2026-12-22 (ADR-0059 amendment, points 3 and 4).
- `Outcome.LeaderEnded` is true only with proof from before the first signal, and
  false in doubt. A SIGTERM that failed reached nobody, so a leader that ended
  during the grace after it ended on its own as well: `already_exited`, no error. macOS answers
  EPERM for a group whose last member is just exiting. An empty group is no such proof: the leader may have moved to
  another group. Callers use it to tell a completed child from a cancelled one,
  never the exit status alone.
- Never hold `goneMu` while reading the process table: a signal would wait for it.
- `GroupMembers` refuses a `/proc` of another pid namespace or mounted with
  `hidepid`, for root too: a hidden member would make the list wrong without a sign.
- One scan of `/proc` proves nothing: a member may fork and exit between being
  listed and being read. On Linux a list without a live member needs two scans
  with an unchanged last process id (`/proc/loadavg`) around both; the argument is
  at `scanGroupTwice`. It gives up (error, `Empty` false) while other programs
  keep forking. On macOS such a list is not proof, and `Empty` does not use it.
- A stat line with group `-1` belongs to a process released while it was read, often
  a stranger. `readStat` reads such a line again instead of failing the listing or
  skipping the id: after an exec by another thread the id names a live process. A
  line that stays `-1`, or has no group, still fails the listing.
- `ListGroups` must answer no more than `GroupMembers` would: its two scans and
  two readings of the last process id are shared by all asked groups, and a group
  they do not settle is asked again alone.
- `ReadHost` fails in a time namespace with a boot time offset: `/proc` shows
  every start time shifted there.
- Reading an identity reports "cannot be read" as an error, never as a guess or
  as `ErrNoProcess`: that needs ESRCH from the kernel. Reading signals nothing
  and gives no right to signal.
- Tests synchronize on a readiness line from the child, never on sleeps. The
  `exit-main-thread` helper must run from `init`, the only Go code guaranteed to
  run on the main thread.
- Windows ownership is a Job Object with `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`
  and no breakaway (F3.4a). It controls lifetime only, not confinement. The child
  starts `CREATE_SUSPENDED | CREATE_NEW_PROCESS_GROUP`, is assigned to the job and
  then resumed, so it cannot spawn before it is owned; any failure in that
  sequence kills the child and fails `Start` (the hook `started` returns an
  error). The job handle is the only termination authority: `TerminateJobObject`
  after a bounded grace, `ActiveProcesses == 0` is "empty". The one PID use is
  `OpenProcess` on our own just-created child, whose pid cannot be recycled while
  `os.Process` holds its handle.
- Graceful on Windows is `CTRL_BREAK_EVENT` to our own group (the leader's pid),
  never sent after the leader was reaped. Without a console it cannot be sent;
  Terminate then waits `unavailableGraceful` (500 ms, at most the grace) and
  forces. A descendant that outlives its leader keeps the job open so a later
  Terminate still ends it; the handle is closed once the job is empty (leader
  reaped, or Terminate verified), and the OS closes it with the process.
- Windows tests: a Go child dies on CTRL_BREAK, so any test that must prove "only
  the job ended it" uses the `hold-deaf` helper, which handles every console
  event. Hold process handles, not pids, when asserting a process is gone.
