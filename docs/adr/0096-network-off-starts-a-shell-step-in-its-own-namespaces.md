# ADR-0096 - `network: off` starts a Shell step in its own namespaces

**Status:** accepted (owner, 2026-12-31, #740 D3 = A)
**Date:** 2026-12-29
**Amends:** ADR-0029 (decision 8, `network: off`)

## Context

ADR-0029 chose user and network namespaces through `SysProcAttr.Cloneflags` for `network: off` on Linux. F3.9a refused
such a node in enforce mode, because nothing held it. F3.9b T9 builds the mechanism beside the write confinement of
ADR-0094. Distributions restrict unprivileged user namespaces in different ways (a sysctl, an AppArmor profile, a limit
of zero), so no version or setting says whether a start will work. The approval level (F3.9d) relies on `applied`, so
the word must not cover a gap.

## Decision

1. **What is held.** In enforce mode on Linux a Shell node with `network: off` starts in a new user namespace and a new
   network namespace. No network interface is up there, so IP sockets reach neither loopback nor anything outside, and
   abstract Unix sockets of the machine are not visible. Everything the command starts inherits this; a namespace it
   makes itself holds another empty network and leads back to none. The record says `prevented` and `applied: true`, and
   a refused connection is an ordinary error of the command.
2. **What is not held.** Unix sockets that have a file path stay reachable, with whatever the service behind them does.
   Sockets that do not belong to a network namespace, such as the vsock of a virtual machine, are not covered.
3. **One helper, both limits.** The namespaces are asked for in the start of the ADR-0094 helper, not by the helper:
   a process with several threads, which every Go program is, cannot move itself into a new user namespace. The limits
   beyond the start need code between the start and the command (giving up capabilities, checking, the write rules), so
   the same helper carries them. The order is fixed: namespaces at the start, then in the helper the proof that no
   interface is up, the capabilities, and last the write rules. A node with only `network: off` gets no temporary
   directory and keeps its environment.
4. **Identity.** The user and group IDs are mapped to themselves, one each, with `setgroups` denied. `id -u` and `id -g`
   are unchanged, and a file the step creates has the user's real owner. Other groups still give access but show as the
   overflow group (`nogroup`). No PID namespace is made: the step's process IDs are those the host sees, so process
   groups, signals, exit codes and the owned-process record (ADR-0083) are as before.
5. **No power.** The helper empties the capability sets (also the bounding set when it holds them, which is the case for
   a root runner), sets `no_new_privs` and proves both. The step cannot configure an interface, mount, enter the
   runner's namespaces or read the runner's open files.
6. **No open connection comes along.** A socket as a standard stream refuses the start, and every descriptor beyond the
   standard streams is closed at the start. The helper gives up the terminal as for ADR-0094 decision 7, because a step
   that types into the user's shell reaches the network through it.
7. **The probe does what a launch does.** It starts the helper in new namespaces in a child bounded to 10 s; the helper
   proves that it has no interface and no capability, and ends. It runs only for a graph where a Shell node asks for
   `network: off`. Where it fails, the state is `unenforceable` and
   enforce mode refuses the run at preflight. A namespace that can no longer be made at the start of a node ends it
   `policy_blocked` with `enforcement_unavailable` under `network`; the command never runs with the network.
8. **A `test_command` Gate.** A node whose loop has one is `unenforceable` for `network: off`, because nothing takes the
   network from the Gate's command (F3.9f). Isolated (`isolation: worktree`) and looping nodes are held. Changed by
   F3.9f T4: the Gate runs without the network too, so this no longer refuses the node (ADR-0068, amendment
   2026-12-30, item 3).
9. **The working directory.** A directory the user cannot enter is a start failure, as in audit mode. The runner asks
   with its effective IDs before the confined start, since inside its namespace the helper could enter it. The same
   holds for a node confined for `paths.write` (ADR-0094).
10. **Unchanged.** `network: on`, an undeclared `network` and audit mode behave as before: nothing is taken away, the
   state is `unenforceable` or `unobserved` and `applied` is false. macOS, Windows and Agent nodes stay `unenforceable`.

**Note (F3.9f, ADR-0068, amendment 2026-12-30).** A loop's `test_command` check without a network is started the same
way. Unlike a Shell step it gets the loopback of its namespace brought up where the system allows it, so that it
reaches servers it started itself; the helper is handed `CAP_NET_ADMIN` for that and gives it up before the command
starts. A Shell node's own command keeps decision 1.

## Alternatives considered

### Move the helper into the namespaces itself (`unshare`)

Pros: one place for every limit.

Cons: the kernel refuses a new user namespace to a process with several threads.

### Landlock network rules

Pros: no namespaces.

Cons: they cover TCP only and need Linux 6.7.

### A seccomp filter that refuses socket families

Pros: could also cover families outside network namespaces.

Cons: it has to know every way to make a socket on every architecture; not used in v0.

## Consequences

### Positive

- Enforce mode can run a Shell step that must not use the network.
- A Shell node with `paths.write` and `network: off` can have both held, which approval level L1 asks for.

### Negative / trade-offs

- It is not a sandbox; reading is not limited, and a local service behind a socket file can act for the step.
- The step cannot use `sudo` or other setuid programs, and files of other users appear to belong to `nobody`. A tool
  that checks the owner of a system file, such as `ssh` for its configuration, may refuse it.
- A root runner's step has no capabilities: it can use only what the owner and mode of a file allow to root itself.
- Each preflight and permissions preview of a graph that asks for `network: off` starts one short child process.
- Where an ordinary user cannot create these namespaces, enforce mode keeps refusing `network: off`. Some restrictions of
  distributions make it refuse; Ubuntu 24.04's AppArmor rule does not (GitHub-hosted runner, 2026-12-29).

## Compatibility and migration

No graph, event or API change. A graph with `network: off` that enforce mode refused can now run on Linux. Audit runs
are unchanged.

## Validation

`TestNetworkNamespaceBlocksLoopbackConnect`, `TestCommandWithoutNetworkReachesNoListener`,
`TestCommandWithoutNetworkKeepsItsIdentityAndHasNoPower`, `TestRootStepWithoutNetworkHoldsNoCapability`,
`TestNestedNamespacesGiveNoNetworkBack`, `TestOpenSocketOfTheRunnerDoesNotReachACommandWithoutNetwork`,
`TestSocketAsStandardStreamIsRefused`, `TestWriteAndNetworkLimitsHoldTogether`,
`TestWithoutNamespacesProbeFailsAndNothingStarts`, `TestEnforceWithoutNamespacesFailsPreflight`,
`TestCommandWithoutNetworkIsCancelled`, `TestCommandWithoutNetworkTimesOut`,
`TestCommandWithoutNetworkKeepsItsProcessContract`, `TestCommandWithoutNetworkInADirectoryThatCannotBeEntered`,
`TestDirectoryTheUserCannotEnterIsAStartFailure`, `TestHelperRefusesAnInterfaceThatIsUp`,
`TestFinishedOfflineStartAndProbeLeaveNoChild`, `TestProbeOfAHangingHelperEndsAtItsBound` and
`TestNetworkIsProbedOnlyWhenAskedFor`. They skip on a machine
that cannot make the namespaces; with `TARMIND_REQUIRE_NETNS` set they fail instead. The Linux CI job sets it in its
`Network namespaces` step, which lifts Ubuntu 24.04's AppArmor restriction first. The `Check` and `Race` steps before it
run under the restriction.
