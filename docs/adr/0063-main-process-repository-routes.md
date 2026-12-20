# ADR-0063 - Main-process repository routes and the sidecar's repository set

**Status:** accepted (owner, 2026-12-03, #286 decision 1=A)
**Date:** 2026-12-03
**Feature:** F2.13 (`docs/features/F2.13-repository-list.md`)
**Builds on:** ADR-0019 (loopback API, bearer token, Host check), ADR-0021 (grants, main-only
`/graphs/grants`, the renderer's exact allowlist). It adds routes under those rules and amends neither.
**Amended:** see "Amendment: readability check before Git" below (2026-12-17, PR #299) and "Amendment:
the root's name in a `not_repository_root` refusal" below (2026-12-20, PR #352).
**Related:** ADR-0025 (capability report: no paths), ADR-0059 (hardened Git runner, process trees),
ADR-0060 (PR #287, F2.14: whether `serve` refuses an Agent workspace outside the list)

## Context

F2.13 gives the desktop a local list of repositories (Git working-tree roots with a committed HEAD) that
the person adds by choosing a folder in a native dialog. The check that a folder is such a root must run in
the engine, through `gitstate.CanonicalWorkspace` and its hardened, bounded Git runner, because main and the
renderer must not start Git themselves. F2.14 (owner decision D4=A on #283) takes Agent workspaces from this
list, so the sidecar must also know which roots are listed.

Today no route accepts a folder path from main. `POST /graphs/grants` (ADR-0021) takes a graph file path and
is reachable only from main: the bearer token is printed once on the sidecar's stdout to its parent and kept
in Electron main (`desktop/electron/main.cjs`), the renderer never sees it, and main forwards renderer
requests only through the exact allowlist in `desktop/electron/allowlist.cjs`, which excludes
`/graphs/grants`. A new route that takes a folder path widens what main asks the sidecar to touch (read-only
Git metadata of a folder) and changes the loopback API contract, so it needs an ADR (AGENTS.md).

## Decision

1. **Routes.** Two routes, on the existing loopback listener, with the bearer token, exact Host check and no
   CORS of ADR-0019. No new listener, port or token.

   | Route | Body / answer |
   | --- | --- |
   | `POST /repositories/grants` | body `{"path": "<absolute folder path>"}`. 200 `{"grant", "status": "ready", "root", "label"}` when the folder is the root of a non-bare Git working tree with a committed HEAD; `root` is the canonical root (symlinks resolved), `label` its base name, `grant` an opaque id (128 random bits, hex). 422 otherwise, with `error.code` one of `missing`, `not_accessible`, `not_git_repository`, `not_repository_root`, `no_commit`, `git_unavailable`. 409 `too_many` at the bound. 400 for a malformed body. Every refusal uses the API's existing error envelope `{"error": {"code", "message"}}`. |
   | `DELETE /repositories/grants/{grant}` | 204 when the grant was held; 404 `not_found` otherwise (including a second delete). |

   Registering a root that is already held re-validates it and answers with the **same** grant (the set is
   keyed by canonical root, so a symlink to a held root also returns its grant). If the re-validation fails,
   the held root is dropped and the refusal is returned, so "Check again" in main is a repeated
   `POST /repositories/grants`, and a check never leaves a stale `ready` root in the set. There is no list
   route: main owns the list (decision 4) and F2.14 reads the set inside the process.

2. **Validation.** The handler runs `gitstate.CanonicalWorkspace` unchanged (absolute path, symlinks
   resolved, `git rev-parse --show-toplevel` equal to the folder, `git rev-parse --verify HEAD`), through the
   hardened runner (structured argv, controlled environment, no hooks, no global or system config, 5 s and
   output bounds per call, process-tree ownership per ADR-0059). The implementing PR adds a typed
   classification of its failures (a typed error kind in `gitstate`, compared with `errors.As`, never by
   message) that maps to the codes above; a bare repository is `not_git_repository`, a missing Git binary
   (`gitlocate`) is `git_unavailable`, `fs.ErrNotExist` is `missing`, `fs.ErrPermission` is
   `not_accessible`. The Agent contract's acceptance rule for `workspace` does not change. Validation reads
   no file contents and contacts no remote.

3. **Main only.** The renderer can never reach these routes:
   - the token stays in Electron main, as for every route (ADR-0019); the renderer has no token, port or
     network access of its own;
   - the routes are not added to `allowlist.cjs`, so `ap:request` answers 400 and forwards nothing, exactly
     as for `/graphs/grants` (ADR-0021 decision 2: "any later administrative route is never forwarded"); an
     allowlist test covers both routes and their method and case variants;
   - the preload bridge exposes only id-based methods (`repositories()`, `addRepository()`,
     `removeRepository(id)`, `recheckRepositories()`); no bridge method accepts a path. The path main sends
     comes from its own native folder dialog or its own `repositories.json`.

   A separate main-only token was considered and rejected (Alternative C): the renderer already holds no
   token, and every other token holder (an API script) can already run Shell commands, so the token stays
   the unit of authority (ADR-0060 decision 7).

4. **Persistence.** Desktop's `repositories.json` (user data, version 1, mode 0600, atomic write, F2.13
   requirement 5) is the only durable copy and the source of truth. The sidecar's set is in memory, dies with
   the process and is never written to disk, the run store or an event. At every sidecar start, including a
   restart for an adapter change (ADR-0060 decision 6), main registers every stored entry again in file order
   and records each answer as the entry's status; until an answer arrives the entry is `unknown`. Main maps
   its stable entry ids to the current process's grants; grants are never persisted.

5. **Bounds.** At most 50 held roots per sidecar process (the desktop list's bound); the 51st distinct root
   is refused with 409 `too_many` and nothing is held. Bodies use the existing 64 KiB cap and unknown fields
   are refused (`DisallowUnknownFields`, as `/graphs/grants`). `path` must be valid UTF-8 without NUL, at
   most 4096 bytes and absolute; otherwise 400 with nothing run. The set is guarded by the server's lock;
   concurrent registrations of the same root end with one held grant.

6. **What answers carry.** Only the canonical root (to main, on success), its base name and typed codes.
   Refusal messages are fixed English texts without the path. The sidecar never logs a repository path,
   never puts one in an event, the run store, the capability report (ADR-0025) or a diagnostic, and its
   stderr stays unforwarded.

7. **Not an enforcement point here.** The set does not change how a run validates or executes. Whether
   `serve` refuses an Agent workspace whose canonical root is not in the set is decided for F2.14 by ADR-0060
   (PR #287); this ADR only provides the set such a check would consult. The list is not a sandbox: an Agent
   in a listed repository can still write anywhere its process can (ADR-0010, ADR-0051 to ADR-0057).

## Alternatives considered

### A. `serve --repository PATH` flags at start (#286 decision 1 option B)

Pros:

- No new route; the set is fixed and visible in the process arguments.

Cons:

- Every add or remove restarts the sidecar, which cancels active runs and drops graph grants (ADR-0019,
  ADR-0021). Paths would sit in the process table. Rejected.

### B. A stateless `POST /repositories/check {path}` (option C)

Pros:

- Smallest surface: validation only, no state in the sidecar.

Cons:

- The sidecar would not know the list, so ADR-0060's workspace rule could not be enforced without another
  route. Rejected.

### C. A second token reserved for main-only routes

Pros:

- An API client holding only the general token could not register repositories.

Cons:

- The renderer holds no token in either design, so it gains nothing against a compromised renderer. The
  general token already authorizes Shell execution; a narrower token for read-only Git metadata would be a
  second secret to deliver and keep out of logs for no gain. Rejected.

## Consequences

### Positive

- Folder validation stays in the engine's hardened Git runner; main and the renderer run no Git.
- The renderer addresses repositories by id and can neither register nor revoke a path.
- The sidecar's set always matches the desktop file after a start, so F2.14 has one place to consult.

### Negative / trade-offs

- Main and sidecar both hold repository state; main must re-register after every sidecar start, and an entry
  is `unknown` until then.
- Any token holder can make the sidecar run `git rev-parse` in a folder the user can read. The effect is
  bounded (read-only metadata, bounded runner, 50 roots) and no larger than what the token already allows.
- `missing` / `not_accessible` / `no_commit` detection depends on the typed classification the implementing
  PR adds to `gitstate`.

## Compatibility and migration

Additive: two new routes. Existing routes, request and answer shapes, the event schema, the run store, the
graph schema and the Agent `workspace` contract (an absolute path) are unchanged. The allowlist does not
change. Graph files written with a workspace from the list hold an absolute, machine-specific path, as
today (#286 decision 5=A); a portable reference would need its own ADR.

## Validation

- Go tests in `internal/api` with temporary directories: every code in decision 1, a symlink resolved to
  the canonical root, a re-registration returning the same grant, a re-validation that drops a root, 404 on a
  second delete, 409 at the 51st root, 400 for an oversized, relative, NUL-containing or unknown-field body,
  401 without the token and 421 with a wrong Host, a fresh server holding no grants; `go test -race`.
- vitest: `allowlist.test.ts` refuses both routes; `repositories.test.ts` re-registers the stored list on a
  sidecar start and records `unknown` when the sidecar does not answer.
- A privacy test: a path containing a marker string never appears in events, the capability report,
  "Copy diagnostics" or sidecar stdout (F2.13-AC10).

## Amendment: readability check before Git (2026-12-17, PR #299)

Decision 2 says the handler runs `gitstate.CanonicalWorkspace` unchanged. The implementing PR changed it:
after resolving symlinks, `CanonicalWorkspace` now opens the resolved root (`os.Open`) and checks that it is a
directory before running Git, so that a filesystem failure is classified as `missing` or `not_accessible`
rather than as a Git failure. Consequences, recorded as implemented (the owner accepted proceeding):

- A root the process can traverse but not read (an execute-only directory) is now refused as
  `not_accessible`; before, the check never read the directory itself and only Git decided. `CanonicalWorkspace` is shared, so this applies to
  every caller (Agent `workspace` evidence, F1.8 scope snapshots, attempt diffs, F3.1 worktree preflight),
  not only `POST /repositories/grants`.
- A resolved path that is not a directory is `not_git_repository`.
- A Git run that starts but times out, is cancelled or overflows its output bound has its own kind in
  `gitstate` (`inspection_failed`); the route reports it as `git_unavailable`, so the API codes in decision 1
  are unchanged.

Every refusal still reads no file contents and contacts no remote.

## Amendment: the root's name in a `not_repository_root` refusal (2026-12-20, PR #352)

Decision 1 says every refusal uses the envelope `{"error": {"code", "message"}}`, and "Compatibility and
migration" says answer shapes are unchanged. F2.13 requirement 3 (owner-decided spec) requires the
`not_repository_root` remedy to name the root folder, which only the engine knows (main runs no Git). PR #352
therefore adds one field to that refusal only:

- `POST /repositories/grants` answers a `not_repository_root` refusal with 422
  `{"error": {"code": "not_repository_root", "message"}, "root_label": "<name>"}`. `root_label` is the base
  name of the folder's working-tree root, the same kind of value as `label` on success, which decision 6
  already allows in answers ("its base name"). It is one path element, never a path: the engine omits it when
  the root does not resolve, or when the name is empty, `.`, `..`, not valid UTF-8, or holds `/`, `\` or NUL.
  Every other refusal is unchanged and carries no `root_label`.
- The field is additive (`omitempty` on the shared error envelope); a client that ignores it sees the answer
  of decision 1. The message stays the fixed English text without the path.
- Main checks the name again (and the message, which it passes on for every typed refusal so it can be
  shown as received, requirement 3) and drops either when it holds a separator or NUL, is `.`/`..` or is
  longer than 512 characters. Neither is persisted, logged or put in an event.

Decision 6's list of what answers carry is unchanged in substance: the root's base name was already in it.
