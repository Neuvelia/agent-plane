# ADR-0068 - Fail-closed confinement for test_command checks

**Status:** accepted
**Date:** 2026-11-27
**Accepted:** by the owner on 2026-12-21 (PR #208), together with the F3.9f spec decisions: if F3.9f
lands before F3.9 it creates the shared helper with exactly the F3.9 FR13/FR14 semantics and F3.9 extends it;
`required` is not made the default for Agent-producer loops now (decided after one release of real use,
through a new ADR); no structured `confinement` field on `gate_check` now (waits for F3.9 `policy_evaluated`).
The owner ticked the same answers on #205, which names this record by its first number, 0049: D1 = A (the read
masking is accepted), D2 = A (the launcher that lands first is reused), D3 = A (a default is decided later).
**Amendment 2026-12-30** (section below, accepted by the owner on 2026-12-31, #740 D8 = A): how the list is made unreadable, a private localhost, and the
execution policy as a second way in. It changes decision 2 and the capability wording of decision 5.
**Feature:** F3.9f (issue #205)
**Amends:** ADR-0029 / F3.9 v0 scope (adds read masking of a fixed credential list); ADR-0042 (an opt-in confined mode); with the amendment, ADR-0094 decision 2 and ADR-0096 decisions 1 and 8 for a loop's `test_command` Gate

## Context

ADR-0042 lets a loop Gate run an author-chosen test command with the runner's
privileges. It records this as a declared, unenforced side-effect policy. In
practice the command executes code an Agent has just produced. F3.9 v0 plans
`network: off` (user and network namespaces) and `paths.write` (Landlock
through a re-exec helper) for Shell nodes, but read confinement is explicitly
out of its scope, and Gates are not covered.

The reference project of the adoption analysis
(`kacwojdev/agent-control-plane`, `docs/security-review-2026-10.md`) treats a
fail-closed check sandbox as its central guardrail: no network, scrubbed
environment, tmpfs over credential directories, and a selftest as the
container healthcheck. Users relying on that cannot adopt a tool that runs
checks unconfined.

## Decision

1. **`confinement: required` on a `test_command` Gate selects one fixed
   profile.** The default is `none`; graphs without the key are unchanged.
2. **The profile on Linux:**
   - a new user and network namespace (F3.9 FR14);
   - Landlock write rules for the Gate `cwd` tree and a private `TMPDIR` only
     (the F3.9 FR13 helper);
   - a new mount namespace in which each existing entry of a fixed list under
     the runner's `HOME` is masked. A directory gets an empty read-only tmpfs;
     a file gets a read-only bind of `/dev/null`;
   - `PR_SET_NO_NEW_PRIVS`;
   - the environment rules of ADR-0042, unchanged.

   The list is fixed in the F3.9f spec. Changing it requires amending this
   ADR.
3. **Fail closed.** Preflight probes each element. Any element `unenforceable`
   on this machine means the node fails before `run_started`
   (`E_CONFINEMENT_UNAVAILABLE`, naming the mechanism and the remedy). The
   helper verifies each element after applying it and refuses to `exec` on any
   failure. There is no degraded or audit mode for `required`.
4. **One helper.** The confinement helper is the F3.9 helper, extended with
   the mount namespace step. Whichever feature lands first creates it with the
   F3.9 FR13/FR14 semantics, so there is never a second launcher.
5. **Honest vocabulary.** The profile is reported with the F3.9 states
   (`prevented` / `unenforceable`) and never as "sandboxed". The capability
   report gains `check_confinement`, which is `prevented` only after a passing
   selftest.

## Alternatives considered

### A. Wait for F3.9 and express the same via a general policy

Pros:

- One surface.

Cons:

- F3.9 v0 excludes read confinement and Gates.
- The general policy language is larger and later. Adoption is blocked until
  then.

### B. Container or VM per check (Docker, Firecracker)

Pros:

- Stronger isolation.

Cons:

- A runtime dependency and an installation burden.
- Not local-first by default.
- Slower.

Can be offered later as F3.12 (Docker) integration.

### C. Configurable mask list and profile in the graph

Pros:

- Flexible.

Cons:

- A policy language in the graph, ahead of F3.9.
- Authors could weaken it per graph.
- Review burden.

### D. Mask the whole `HOME`

Pros:

- Simple and strong.

Cons:

- Breaks most toolchains (caches, Go module cache, npm, pip, cargo) and makes
  checks slow or failing.

## Consequences

### Positive

- Checks of agent-written code cannot reach the network, write outside the
  worktree or read the common credential stores, or they do not run at all.
- Adopting users keep the guardrail they rely on.

### Negative / trade-offs

- Linux only. macOS and Windows users cannot use `required` until a later
  decision (Windows confinement is F3.9e).
- Distributions that restrict unprivileged user namespaces (for example
  through AppArmor) need a sysctl or profile change. Docs must say so.
- A fixed list can miss a tool's credential location. The list is
  conservative and amendable by ADR.
- Toolchains that need the network during tests (dependency download) fail.
  Authors must vendor dependencies or not use `required`.

## Compatibility and migration

Additive. No change to existing Gates, hashes or events. The reason text of
confined checks gains a suffix.

## Validation

F3.9f acceptance criteria on a Linux runner with user namespaces, and a
recorded run on a distribution where they are restricted, showing the
fail-closed preflight error.

**Recorded 2026-12-31** (#736; jobs and details in the F3.9f spec, implementation notes, T6). CI run
[52985273960](https://github.com/Neuvelia/agent-plane/actions/runs/52985273960), commit `87dff2d2`:

- On `ubuntu-24.04` with `kernel.apparmor_restrict_unprivileged_userns = 1`, preflight refused a `required` check
  before the producer started (`a confined command cannot be started: exec: permission denied`). So the whole profile
  is unavailable on that machine, also for a check that needs no localhost.
- With a private localhost the four named tests passed on Ubuntu 26.04 with the restriction lifted. This proof has no
  recorded run on Ubuntu 24.04.

**Recorded 2027-01-01** (#736): both proofs passed again with the same outcomes on commit `1bf8e57b`, CI run
[53208110374](https://github.com/Neuvelia/agent-plane/actions/runs/53208110374). The refusal on Ubuntu 24.04 is not what
the amendment below expects of a machine without a private localhost (the run starts and says so). Open until the owner
decides (#736).

## Amendment 2026-12-30: one mechanism for reading, a private localhost, and the policy entry

**Status of this amendment:** accepted (owner, 2026-12-31, #740 D8 = A).

**Why.** F3.9b built the launcher (ADR-0094, ADR-0096), so D2 is settled: this feature extends it. Experiments on
Linux 6.6 with Landlock version 3 showed that three parts of the decision need a change before they are built.

**Change.**

1. **Landlock instead of a mount namespace for the credential list (replaces part of decision 2).** The ruleset that
   limits writes also handles reading file contents, and grants it everywhere except below the listed entries.
   - A mount needs a capability inside the user namespace. Ubuntu 24.04 is documented to withhold capabilities
     there, so by default the profile would be unavailable on it. Landlock needs none.
   - A file mask ends when another program replaces the file by renaming, as many tools do when they save. In the
     experiment the check then read the new content. With the Landlock rule it stayed refused.
   - The result differs in one way: the check gets "permission denied" instead of an empty directory or file, and can
     still see the names.
   - An entry counts whether or not it exists, and a linked entry covers its target too. A check whose `cwd` contains
     or lies below an entry is refused.
   - Landlock has no rule that denies, so reading is granted entry by entry in each directory that leads to an entry.
     What appears directly in such a directory after the start is not readable; a file or directory that lay there at
     the start keeps its rule when another program renames it, also into a listed place.
   - A rule belongs to a file, not to a path, and a file system can be mounted more than once (WSL2 with desktop support
     shows its disk a second time). So every other path the kernel's mount table gives for an entry counts as an entry,
     and nothing that is an entry, or on the way to one, gets a rule under another name. Where the table cannot be read
     or does not tell the paths of an entry, the profile is unavailable. Mounts made after the start, an overlay beside
     `HOME` whose layers the table does not name by their present path, and another file system that shows the same files
     by itself, are not known. Refusing every overlay of that kind would refuse ordinary container hosts.
   - A link that is an entry is followed; a link inside a listed directory is not. Following those was considered. They
     often lead to ordinary directories, such as a project, which would become unreadable or refuse a check there, so
     the limit is documented instead.
2. **A private localhost.** The helper brings up the loopback of the new network namespace before it gives up its
   capabilities; for that it is handed `CAP_NET_ADMIN` in that namespace, which a launch asks for only after a probe. Test suites commonly start a server and connect to it; without this they fail with "network is
   unreachable". No service of the machine is reachable through it. This applies to checks only: a Shell node's own
   command keeps ADR-0096 decision 1. Where the capability is withheld the run starts without a localhost and says so.
3. **The execution policy as a second way in.** In enforce mode the applied `paths.write` and `network: off` of a
   Shell producer also hold its `test_command` Gate, so such a loop is no longer `unenforceable` (ADR-0094 decision 2,
   ADR-0096 decision 8). `confinement: required` works in every policy mode and for Agent producers. With both, both
   hold.
4. **Failure codes.** `required` gives `E_CONFINEMENT_UNAVAILABLE` in preflight and `E_CONFINEMENT_FAILED` at the
   start. The policy entry keeps `policy_unenforceable` and `policy_blocked`. A machine without a private localhost
   gives the preflight warning `W_CONFINEMENT_LOCALHOST`.
5. **Environment.** The runner sets `TMPDIR` and, unless the check gives one, `GOCACHE`, both in the private directory.
6. **Capability report (rewords decision 5).** The report has a closed set of statuses, so `check_confinement` is
   `available` after a passing probe. `prevented` and `unenforceable` stay the words of the permissions report.
7. **Additions to the list (owner, 2026-12-30).** Beside the 14 entries: the logins of the supported agents
   (`.codex`, `.claude`, `.claude.json`, `.gemini`, `.grok`, `.copilot`, `.cursor`, `.config/cursor`,
   `.config/opencode`, `.local/share/opencode`), browser profiles (`.mozilla`, `.config/google-chrome`,
   `.config/chromium`, `snap/firefox/common/.mozilla`, `snap/chromium/common/chromium`) and keyrings
   (`.local/share/keyrings`, `.password-store`). Of the same categories, added in review: the other place of Git's
   credential store (`.config/git/credentials`) and the backup of an agent's login (`.claude.json.backup`). The F3.9f spec holds the list.

**Owner answers, 2026-12-30.** A machine without a private localhost runs the check and says so. The list includes the
additions of item 7. No build cache is kept between attempts. Services behind socket files stay reachable in the first
version, documented.

**Alternatives considered.**

- *A mount namespace as decided.* The check sees an empty place, which some tools handle better. Rejected for the two
  reasons in item 1.
- *Both, chosen by machine.* Two behaviours of one key, and twice the tests.
- *Refuse a machine without a private localhost.* Simpler to explain. It would refuse the profile on a default
  Ubuntu 24.04, also for checks that need no localhost. The owner chose to run and say so.
- *Set `XDG_CACHE_HOME` instead of `GOCACHE`.* More general, but it also hides caches that a check needs to read, such
  as installed test browsers.

**Consequences.**

- One mechanism holds reading and writing, and nothing is mounted.
- `/dev/shm` cannot be written, so locks of Python's `multiprocessing` fail, as ADR-0094 says for Shell steps.
- A Go check compiles into an empty cache each time: 4.4 s on 32 cores and 9.4 s on 2 for a small module.
- Services behind a socket file stay reachable, as in ADR-0096.
- No event, graph schema version or stored data changes.

**Evidence.** Measured with a prototype of the launcher outside the repository. The behaviour of Ubuntu 24.04 is taken
from its documentation and from the skipped tests of ADR-0096, not measured; a run without the capabilities gave the
expected result here. T2 and T6 of the F3.9f plan measure it.
