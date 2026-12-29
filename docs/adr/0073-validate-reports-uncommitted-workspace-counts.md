# ADR-0073 - Validate reports uncommitted-file counts for shared Agent workspaces

**Status:** accepted (owner, 2026-12-03: D1 = A and D2 = A ticked on #211)
**Date:** 2026-12-03
**Feature:** F2.5e follow-up (#211); engine slice only
**Amends:** [ADR-0021](0021-local-graph-document-api-and-write-trust.md) (the `POST /graphs/validate` response)
**Related:** ADR-0019 (loopback API), ADR-0024 (workspace isolation), ADR-0016 (changed-files scope)

## Context

The New run preflight warns that Agent nodes sharing a working tree can edit files the user has not
committed, and that the scope check only flags out-of-scope edits afterwards (ADR-0016, ADR-0024). The
artboard shows how many files are affected; F2.5e cannot, because no API reports the working-tree state
before a run (#211). This decision changes the `POST /graphs/validate` response, a durable API contract,
and lets the sidecar read the state of a directory named in a graph, so it needs an ADR.

## Decision (owner decisions recorded 2026-12-03)

1. **D1 = A: an extra field in the validate response; no new route.** For a validation by `grant`,
   `node_info[<node id>].workspace_state` is present on every Agent node that shares its working tree
   (`config.isolation` absent or `none`). It is absent for Agent nodes with `isolation: worktree` (they get
   their own checkout, ADR-0024; nothing is shared), for non-Agent nodes, for a validation by `path` or
   `text`, when the engine runs without the counter, and when the graph does not parse.
2. **D2 = A: counts only; unknown is never 0.** The object is
   `{"status":"counted","modified":N,"untracked":M}` or `{"status":"unknown","reason":R}`. No path, file
   name, diff or content leaves the engine. `modified` is the number of tracked paths whose index or
   working file differs from HEAD (staged or not, deletions and renames included, a rename counting as two
   paths); `untracked` is the number of paths Git lists as untracked after the repository's own ignore
   rules; ignored files are not counted. When the state cannot be read the counts are absent (not `0`) and
   `reason` is one of the closed set `invalid_workspace`, `missing`, `not_a_repository`, `git_unavailable`,
   `timeout`, `filter_driver`, `too_large`, `git_failed`. A clean repository is `counted` with `0` and `0`. A reading failure is never an
   HTTP error: the validation itself still succeeds.
3. **Where the path comes from.** Only from the granted graph file (`config.workspace` of the node). A
   request carrying `path` or `text` is never probed, and the request body has no workspace field (unknown
   fields are rejected as before). A workspace must be absolute; a relative, missing or non-string value is
   `invalid_workspace`. A directory that is not exactly the root of a Git worktree (a subdirectory, a plain
   folder) is `not_a_repository`, so a count never describes a larger tree than the node's workspace.
4. **How it is read.** `gitstate.CountWorkingTree` runs `git rev-parse --show-toplevel`,
   `git config --get-regexp` for filter drivers and
   `git status --porcelain=v1 -z --no-renames --untracked-files=all --ignore-submodules=dirty` through the
   hardened `gitstate.Run` only: no hooks, no pager, no global or system config, no optional locks,
   controlled environment, bounded stdout (4 MiB) and a 3 s bound per command. Stderr is discarded.
   `git status` is not free of side effects: for a file whose stat data changed it runs the repository's
   configured `clean`/`process` filter driver, a command named by the repository's own config. A downloaded
   repository could therefore run code merely by being opened. So, before status, any `filter.<name>.clean`,
   `.smudge` or `.process` key (included files followed, as `worktree` preflight does) makes the state
   `unknown` with reason `filter_driver`, and status is not run. Repositories that use filter drivers, Git
   LFS included, are consequently never counted. Output over the bound is `too_large`.
   `--ignore-submodules=dirty` avoids running status inside submodules: a moved submodule commit counts as
   one modified path, but uncommitted content inside a submodule is not counted.
5. **Seam.** `internal/api` must not import adapters, so `Server.WorkspaceCount` is a composition seam like
   `ValidateDefinition`; `cmd/agentplane` wires it to `gitstate` and maps every error to a reason code.
6. **Cost.** Distinct workspaces (cleaned absolute path) are counted once each, at most four at a time,
   inside one 5 s budget for the whole step. A workspace the budget does not reach is `unknown` with reason
   `timeout`. A graph without a shared Agent workspace pays nothing.

## Alternatives considered

- **D1 B: a new allowlisted read-only route.** Not chosen by the owner; it widens the renderer allowlist
  and the route table for a value only the preflight needs.
- **D1 C: no count.** Not chosen by the owner.
- **D2 B: counts plus paths.** Not chosen by the owner; paths are repository-controlled text and stay out
  of the API until a later decision.

## Consequences

- Additive: existing clients ignore `workspace_state`. Graph schema, event schema and store are unchanged.
- The count is advisory and racy: the tree can change between validation and run. It does not prevent
  writes or isolate anything.
- Validating a granted graph now starts Git when it names shared Agent workspaces. The user opened that
  graph through a native file choice; the paths it names are the same ones a run would use.
- Desktop rendering of the count is a separate change (F2.5e follow-up); until then the field is unused.

## Validation

`internal/api/workspace_state_test.go` (response shape, zero versus unknown, isolated and non-Agent nodes,
de-duplication, grant-only, no path in the state, parallel counting within a budget);
`internal/gitstate/count_test.go` (real repositories: clean, modified, staged, untracked, ignored, deleted,
renamed, no commits, not a repository, subdirectory, missing, Git failure, cancellation);
`cmd/agentplane/workspacecount_test.go`.

## Amendment 2026-12-26: Git never fetches and reads only real repositories

Implemented as recommended; owners may object in review. Amends decision 4, for
the count and for every other Git command started through `gitstate.Run`.

- **What changed.** `gitstate.Environment` always sets `GIT_ALLOW_PROTOCOL=none`
  and `GIT_NO_LAZY_FETCH=1` (the former also covers Git versions that do not know
  the latter), and every call passes `-c safe.bareRepository=explicit`.
- **Why.** Reading a workspace must depend only on what is already on disk. A
  repository's own configuration must not make a read contact a remote or start
  a transport program, and a folder that merely holds Git files is not a
  repository the user chose.
- **Effect on the count.** A partial clone that lacks an object `status` needs is
  `unknown` with reason `git_failed` (the closed set is unchanged). A partial
  clone that has what is needed is still counted. A folder holding Git files
  without a `.git` entry is `not_a_repository`. Linked worktrees and submodules
  use a `.git` file and are read as before.
- **Effect elsewhere.** Snapshots, attempt diffs and worktree isolation fail on a
  missing object instead of fetching it. Fetch the objects yourself first.
  Git older than 2.38 ignores `safe.bareRepository`.

## Amendment 2026-12-29: one limit of Git checks per server (#555)

Decided in chat on 2026-12-29, confirmed by merging. Amends decision 6.

- "At most four at a time" now holds for the whole server, not for one request:
  workspace counts and the work tree questions of `POST /graphs/permissions`
  (F3.9c) share four slots, across all requests.
- A check waits for a slot within the time budget of its own request (5 s). One
  that never gets a slot is reported as one the budget did not reach: a count is
  `unknown` with reason `timeout`, a folder is `unobserved`.
- Git work of runs, repository registration, the capability probe and the CLI
  `graph permissions` do not take a slot.
- Known limit: a Git that ignores SIGTERM keeps its slot until it is killed. One
  hung folder can so make the checks of healthy folders time out for some
  seconds: their count is `unknown`, their folder `unobserved`, and the
  permissions preview may show a predicted blocker for them.
- Known limit: a Git that even SIGKILL cannot end (for example on a dead network
  mount) keeps its slot until `serve` is restarted. Four of them stop all these
  checks: each then reports a timeout.
- A stopping server cancels these checks at once, kills what is left 3 s after
  the start of the stop (at once on a second interrupt) and waits at most 2 s
  more: 5 s in total, independent of `--cancel-grace` (F3.4 spec).
