# ADR-0095 - A command that lists and removes the worktrees and refs runs left

**Status:** accepted (owner, 2026-12-31, #740 D2 = A)
**Date:** 2026-12-29
**Amended:** 2026-12-31, accepted (owner, 2027-01-01, #702 D1 = A): the command on Windows. It
replaces decision 8 for Windows once it is implemented. See "Amendment 2026-12-31" at the end.

## Context

`isolation: worktree` (ADR-0024, ADR-0041) creates linked Git worktrees and refs under `refs/tarmind/`. Retained
worktrees, worktrees left by a crash and every run's refs stay until the user removes them by hand. ADR-0076
decision 6 leaves the removal to a follow-up of F3.1 (#554). A command that deletes data needs a rule for what it
may delete and for what it does when it does not know.

## Decision

1. `tarmind runs worktrees [--repo PATH] [--store-dir DIR] [--remove] [--include-unintegrated] [--json]` works on
   one repository: the one that holds `--repo` (default: the current directory). It reports the Tarmind worktrees
   that repository registers, the run directories of a removal that was cut off, and its refs under
   `refs/tarmind/`.
2. By default it only lists. Removing needs `--remove` (owner decision D3 = A on #554, confirmed by merging).
3. Only what belongs to a **finished** run is removed. An interrupted run is listed only, because `runs resume`
   may need what it left (D1 = A). A running run, a run of which a runner or process may still be alive
   (ADR-0083) and a run whose log cannot be read are never touched.
4. Ownership is proven, never assumed from a name: the run is in the given store, its log names the node run (for
   a worktree) or the node (for a ref) and the source repository, the path or ref has the documented form, and for
   a worktree the repository's own metadata names the directory back, as the removal at resume requires
   (ADR-0070). Anything else is listed with the reason and kept. The temporary worktree of a golden proof
   (F1.4c), named after the node run with `-golden` appended, follows the same rule; its content is judged against
   the base commit, so an applied patch needs `--include-unintegrated`.
5. Content that is held nowhere else is kept unless `--include-unintegrated` is given (D2 = A). That is, for a
   worktree, any modified, untracked or ignored file, a FIFO, socket or device, an index that differs from what
   was recorded, and a commit that no ref holds, the base commit included; and for a ref, a commit that no ref
   outside `refs/tarmind/` contains. The flag covers only such content. It does not widen what is proven to be
   ours: a worktree that holds an entry named `.git` below its root (a nested repository, another worktree, or
   anything else of that name), or that cannot be read completely, is kept with or without the flag.
6. Every removal repeats all of the checks while it holds the run lock, so that no resume starts in between. A ref
   is deleted only while it still has the value that was checked. A worktree is removed with the existing removal
   code and its guards (mounts, replaced directory, changed `.git` file). Tarmind never runs `git worktree prune`,
   and never touches a branch, the index or a worktree that it cannot prove to be a run's. The worktree is walked,
   without following links and ignored directories included, when it is judged and again right before it is
   removed. The repository's settings that would hide a change are overridden; those for line endings and links
   apply, because the checkout wrote the files with them. No command runs a program that the configuration names.
7. Every item has its own result. The exit status is non-zero when something that `--remove` set out to remove was
   not removed.
8. Linux and macOS only, like worktree isolation itself; elsewhere the command says so and does nothing.

## Alternatives considered

### Alternative A: `git worktree prune` and deleting all of `refs/tarmind/`

Pros:

- short.

Cons:

- prune also drops registrations of worktrees that are not ours; a ref may be the only holder of a run's result.

### Alternative B: remove during `runs prune`

Pros:

- one command for cleanup.

Cons:

- `runs prune` deletes run history by the store's retention and runs at `serve` start; deleting Git data there
  would be automatic cleanup, which is not wanted.

### Alternative C: decide from directory and ref names alone

Pros:

- works for runs that were pruned from the store.

Cons:

- a name can be chosen by anyone, and nothing says whether the run ended.

## Consequences

### Positive

- Leftovers can be seen and removed without knowing the Git commands.
- A result that was not merged anywhere is not lost by cleaning up.

### Negative / trade-offs

- Worktrees and refs of runs that are no longer in the store, or in another store, are listed and stay.
- The log of a run without an isolated node records no source repository, so a golden worktree that such a run
  left is listed with its run and stays.
- A run whose recorded source directory is gone (a linked worktree that was removed, a renamed repository) keeps
  its leftovers: nothing proves any longer that this repository is the one.
- The source repository is identified by its path. A copy of the repository put at the recorded path is taken for
  it, so removing from the copy removes the copy's refs of the run.
- A worktree with a nested repository anywhere below it, for example one that a package manager cloned, is removed
  by hand.
- A merge that rewrites commits (squash, cherry-pick) leaves the run's commits uncontained, so its refs need
  `--include-unintegrated`.

- Something written into a worktree between the last check and the deletion is deleted with it. The run is
  finished and locked, so only another program can do that.

## Compatibility and migration

No change to graphs, events or the store format. New CLI command and a `worktrees` object in the CLI JSON
document. `runs prune` is unchanged.

## Validation

The tests of F3.1-AC3 to F3.1-AC8 use temporary repositories and real stored runs.

## Amendment 2026-12-31: `runs worktrees` on Windows

**Status:** accepted (owner, 2027-01-01, #702 D1 = A). Step W-C1 of the plan is implemented (`internal/worktree`); W-C2
to W-C4 are not, so the command is still refused on Windows. The owner decided on 2026-12-31 (#742 D1) that
worktree isolation must work on Windows before Phase 3 ends. With it the owner accepted:

- the command exists on Windows once isolated units run there;
- the folder is removed first, then Git's entry (B3); a live run's own removal uses the same order later, as a change to
  ADR-0082 after #699;
- links to other folders and hidden extra data need `--include-unintegrated` (B2).

**Rule:** once isolated units run on Windows (#700, #701), the command works there with decisions 1 to 7 unchanged. It
removes only what it can prove, and what Windows makes impossible to prove is kept with its reason. Until then it exits
2, as today.

Each statement about Windows says where it comes from: **[code]**, **[test]** (a Windows test in this repository),
**[doc]** (a page of Microsoft's documentation, listed under "Sources"), or **[assumed]** with the test that must confirm
it. Nothing here was run on Windows for this amendment.

### B1. What is proven about a worktree and its owner

The proof of decision 4 is used as it is: the log, the directory name, the recorded place, and the repository's metadata
that names the directory back. On Windows it also means:

- **Names.** The directory is `tarmind-` and 16 hexadecimal digits of a hash of run and node run ID (ADR-0082 section 3)
  **[code]**. A hash cannot be read back, so the command computes the name of every node run in the store and compares, as
  it already does. A directory of a run that is not in the store is `run_unknown`; the message cannot name a run. If two
  node runs of the store have the same name, the directory is `not_proven`. The metadata of a worktree is named after
  the directory, with digits when that name was taken. The fixed length keeps the two apart **[code]**.
- **Paths.** The same directory can be written with another drive letter case, an 8.3 name **[doc 1]** or `/`. Paths from
  Git, the log and the metadata are compared only in the canonical form of `internal/canonpath`
  **[test]** `TestResolveGivesEveryNameOfADirectoryOneForm`. If the directory is gone, its parent is resolved. Today the
  command compares some of them as text.
- **Root.** The parent directory must have the owner and the access list that a worktree root needs **[test]**
  `TestNewManagerVerifiesOwnerAndAccessListOfAnExistingRoot`. Otherwise its worktrees are `not_proven`. The root is never
  created.
- **Network and WSL.** A repository or a root on a network path is refused, as in isolation (ADR-0082 section 5). A
  worktree that Git in WSL made is registered with a Linux path and is not proven.

### B2. What counts as content

- **Untouched files must look untouched.** Two settings of the comparison are wrong on Windows today and change there:
  - the effective `core.autocrlf` and `core.eol` of the user are read once and passed on, as isolation does (ADR-0082
    section 1a). They are not in the log: if the user changed them since, files can look changed and are kept.
  - `core.fileMode` is `false`, because Windows stores no executable bit. A tracked executable file would otherwise look
    modified. **[assumed]** `TestWindowsWorktreesReadsUntouchedFilesAsUnchanged`.
- **A junction is content**, like a FIFO: the walk reports it as an irregular entry and does not enter it **[code]**. The
  worktree is `uncommitted`. Git is then not asked about the files, because it could read through the junction. With
  `--include-unintegrated` the junction itself is removed, never its target **[test]**
  `TestRemoveLeavesTheTargetOfAJunctionUntouched`. A tracked symbolic link is compared as on Linux.
- **A mounted volume keeps the worktree** (`not_proven`), with or without the flag, as a mount does on Linux. It has the
  same reparse tag as a junction **[doc 2]** and is told apart by its target, a volume name. **[assumed]**
  `TestWindowsWorktreesKeepsAWorktreeWithAMountedVolume`. A reparse point of any other kind is content.
- **A named stream is content.** A file can hold more data beside its normal content **[doc 3]**. Git does not store it,
  and deleting the file deletes it. The walk therefore asks for the streams of every file and directory; any besides the
  normal one makes the worktree `uncommitted`. Browsers mark downloads this way, so such a worktree needs the flag.
  **[assumed]** `TestWindowsWorktreesCountsANamedStreamAsContent`.

### B3. Removal

- **The code of `internal/worktree/confined.go` is reused**: `os.Root` below the worktree root, exactly the proven
  directory, with the identity, lock, `.git` and metadata checks repeated before each try, up to 5 retries 200 ms apart.
  It removes read-only files **[code]** (Go's `os.Root` asks Windows to ignore the attribute) and never follows a link
  **[test]**.
- **The order changes for an adopted worktree on Windows:** first the confined removal of the directory, then the
  targeted `git worktree remove --force <path>` that drops the registration. ADR-0082 section 4 asks Git first. When Git
  meets a locked file it has already dropped the registration, and then nothing proves the rest of the directory any
  more: the next call could only say `not_proven`. With the new order the registration is the last thing to go, so the
  next call proves the rest as a removal that was cut off **[code]** (`proveWithoutPointer`) and finishes it. The same
  holds for a worktree that `runs resume --retry` discards. A worktree that a live run removes keeps the old order for now
  (see "The order in a live run").
- PR #799 (#699) rewrites `finishRemoval`, `removeDirectory` and `deregister` and adds checks that the worktree root is
  still the same directory. The new order keeps all of them, also the one directly before the registration is dropped.
- Three leftovers of the new order need care. If only the empty directory is left, it is removed and its registration is
  dropped too when the metadata of this node run names it; today an empty directory is removed without looking for one.
  If the command was stopped before it reached the `.git` file, the next call sees missing files and says `uncommitted`,
  so finishing needs `--include-unintegrated`. That is the safe side.
- The third leftover: if the command was stopped between its two steps, the directory is gone and the registration is
  left. Today such an item is only kept as `directory_missing` **[code]** (`adopt` in `cmd/tarmind/worktreesjudge.go`;
  `Adopt` returns nothing). On Windows the next call drops exactly that registration, with the same targeted `git
  worktree remove --force <path>`, when its metadata carries the name of this node run and names the missing directory.
  It never runs `git worktree prune`, which would also drop the user's own worktrees. A locked registration is kept, and
  commits that only this metadata still holds need `--include-unintegrated`, as for any worktree. **[assumed]**
  `TestWindowsAdoptDropsTheRegistrationOfAMissingDirectory`.
- What such a live removal left behind (`cleanup_failed`) can have lost its registration. It stays `not_proven` and is
  removed by hand; the message gives the path.
- **A locked file** makes the item `failed`. The detail names the first path that could not be removed and says to close
  the program that uses it and run the command again. The command never looks for that program and never stops one.
- **A process whose working directory is inside** keeps that directory from being deleted **[doc 4]**. The result is the
  same.
- **Long paths.** A path beyond 260 characters is read and removed: Git gets `core.longpaths=true` **[code]**, and
  `os.Root` works from directory to directory. **[assumed]** `TestWindowsWorktreesRemovesAPathBeyondMaxPath`.
- **Refs** are deleted as on Linux. A lock file of another Git process makes the item `failed`.

### B4. A runner that may be alive

This uses the answer of #716, the amendment of 2026-12-31 to
[ADR-0083](0083-owned-process-record-and-orphans-after-a-crash.md): on Windows a runner holds `runner.lock` in the run
directory until nothing of the run is running in it.

| `run.lock` | `runner.lock` | Result for a finished run |
| --- | --- | --- |
| held | any | `run_running` |
| free | held | `processes` |
| free | missing, or cannot be opened | `processes`: nothing proves that the runner is over |
| free | free | the runner is over; the other checks decide |

- With `--remove` the command takes `run.lock` and then `runner.lock`, and keeps both until it ends. An interrupted run
  stays `run_interrupted`.
- Isolated runs never worked on Windows without `runner.lock`, so "missing" costs no user a cleanup.
- A process that left the Job Object, or a child that a crash left suspended, is not seen (ADR-0083, amendment, A4). It
  can make a removal fail. A process that still runs can also write into the worktree after the last check, and that is
  deleted with it (see "Consequences").

### B5. Exit codes and output

The exit codes, states, reasons and the JSON form do not change, and no reason is added. One pair is new: on Windows an
item with the reason `directory_missing` is `removable` when B3 allows its registration to be dropped. A locked file
gives 1. A system that is not Linux, macOS or Windows still gives 2.

### The order in a live run

A live run's own removal on Windows gets the same order, directory first and registration last (owner, 2027-01-01). It is a
later change to ADR-0082 section 4, made after #699. A locked file in a live run then leaves something that this command can
still prove and remove. Until that change, a live run keeps the old order.

### Implementation note (W-C1)

- `Adopt` remembers the identity of the root and of the directory, and the removal refuses any other directory. If the
  directory disappears before the removal has deleted anything, it was moved, and its registration is kept.
- Before the registration is dropped, Git must list exactly one worktree at that path, the registration must be unlocked
  and unchanged, and nothing may be at the place of the directory. Git is given the spelling that it has stored, because
  it cannot resolve a directory that is gone. For the same reason a missing directory that Git knows by an 8.3 name of its
  last part is not proven; `directory_missing` stays.
- Git deletes at the path that it has stored, whatever path it is given. When that path goes through a link, the link can
  be changed. So directly before Git runs, the stored path must still resolve to the place of the worktree, and nothing
  may be there. Two short windows are left, because Git looks at the stored path twice:
  - Between this check and Git's first look. If a directory is there at that look, Git goes on only when its `.git` file
    names this registration, as in a copy of the worktree, and then deletes it. It refuses any other directory.
  - Between Git's first and second look, inside the one Git process. Nothing at the path is accepted at the first look,
    and no `.git` file is read. With `--force`, Git then deletes whatever directory is there at the second look,
    recursively and without checking its `.git` file.

  Both were observed with Git 2.43.0 on Linux. Git for Windows was not examined. The checks here cannot close either
  window.
- `Adopt` returns the handle of a missing directory, and `Contents` reports its commits. `adopt` in
  `cmd/tarmind/worktreesjudge.go` does not ask yet: a missing directory stays `directory_missing` and kept until W-C4.
- The canonical comparison and the rule for two node runs with one name apply on every system.

### Alternatives considered

- **B of #702: keep refusing and document manual cleanup.** No work. But the user would have to judge by hand what holds
  work, delete below `%LOCALAPPDATA%`, and know which refs may go; and a locked file is common on Windows.
- **Let Git remove first, as in a run.** One order everywhere. A single locked file then leaves a directory that no later
  call can prove.
- **Prove a directory without registration from its name and place.** It would also cover what a live run left. The
  registration is the only evidence that the repository itself gives, so this would weaken decision 4.
- **Ask Windows which program holds a file (Restart Manager), or delete at the next restart.** More help for the user, but
  the first shows other programs of the user, and the second deletes later, when no check is repeated.

### Consequences

- Leftovers of a crashed run on Windows have a cleanup command, with the guarantees of Linux.
- A worktree where a tool made junctions, as some package managers do, or stored a download is `uncommitted` and needs
  `--include-unintegrated`.
- The walk asks for the streams of every entry, so listing a large worktree is slower on Windows. It was not measured.
- Something written into the worktree between the last check and the deletion is deleted with it, as on Linux. On Windows
  the writer can also be a process of the run that B4 does not see.

### Plan

| Step | Change | Depends on |
| --- | --- | --- |
| W-C1 | `internal/worktree`: the order for adopted worktrees; canonical comparison; two node runs with one name | #699 (PR #799), whose root checks the new order must keep |
| W-C2 | `internal/worktree`: line endings and file mode of the comparison; junctions, mounted volumes and named streams in the walk | - |
| W-C3 | `runner.lock` in the facts and during removal | W-R1 and W-R2 of ADR-0083 |
| W-C4 | Lift the refusal; `adopt` in `cmd/tarmind/worktreesjudge.go` asks for the registration of a missing directory, so that `directory_missing` can be `removable` (B3, B5); CLI help, `docs/cli.md`, the spec | W-C1 to W-C3 green on Windows, #699, #700, #701 |

### Tests that must pass on a Windows runner

A skip counts as a failure. `internal/worktree` (W-C1, W-C2):

- `TestWindowsAdoptedWorktreeLosesItsRegistrationLast`
- `TestWindowsAdoptFinishesARemovalThatALockedFileStopped`
- `TestWindowsAdoptDropsTheRegistrationOfAnEmptyLeftover`
- `TestWindowsAdoptDropsTheRegistrationOfAMissingDirectory` (only that one; another missing worktree stays registered)
- `TestWindowsAdoptMatchesOtherSpellingsOfThePath` (drive letter case, 8.3 name)
- `TestWindowsContentsReadsUntouchedFilesAsUnchanged` (`core.autocrlf` `true`, `input` and `false`; a tracked executable)
- `TestWindowsContentsReportsAJunctionWithoutReadingItsTarget`
- `TestWindowsContentsKeepsAMountedVolume`
- `TestWindowsContentsReportsANamedStream`

`cmd/tarmind/worktrees_windows_test.go` (W-C3, W-C4), each with a real repository and a stored run:

- `TestWindowsWorktreesListsWithoutChangingAnything`
- `TestWindowsWorktreesReadsUntouchedFilesAsUnchanged`
- `TestWindowsWorktreesRemovesAFinishedRun` (worktree, registration and refs; read-only files included)
- `TestWindowsWorktreesRemovesAPathBeyondMaxPath`
- `TestWindowsWorktreesRemovesAJunctionOnlyWhenAskedAndKeepsItsTarget`
- `TestWindowsWorktreesKeepsAWorktreeWithAMountedVolume`
- `TestWindowsWorktreesCountsANamedStreamAsContent`
- `TestWindowsWorktreesReportsALockedFileAndFinishesLater` (exit 1, then 0)
- `TestWindowsWorktreesReportsAWorkingDirectoryInside`
- `TestWindowsWorktreesKeepsARunWhoseRunnerMayBeAlive` (`runner.lock` held, missing, not openable)
- `TestWindowsWorktreesHoldsBothLocksWhileRemoving`
- `TestWindowsWorktreesKeepsARootThatOthersCanOpen`
- `TestWindowsWorktreesExitCodes`

On every system: `TestWorktreesKeepsADirectoryNameOfTwoNodeRuns`, and `TestWorktreesIsNotOfferedOnOtherSystems` in place
of `TestWorktreesIsNotOfferedOnWindows`. The tests of F3.1-AC3 to AC8 in `cmd/tarmind/worktrees*_unix_test.go` stay as
they are.

### Sources

Microsoft Learn, read on 2026-12-31:

1. "Naming Files, Paths, and Namespaces", "Short vs. Long Names" and "Maximum Path Length Limitation"
2. "Determining Whether a Directory Is a Mounted Folder"
3. "File Streams (Local File Systems)"
4. "SetCurrentDirectory function (winbase.h)", note in Remarks
