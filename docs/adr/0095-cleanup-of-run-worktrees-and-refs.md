# ADR-0095 - A command that lists and removes the worktrees and refs runs left

**Status:** accepted (owner, 2026-12-31, #740 D2 = A)
**Date:** 2026-12-29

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
