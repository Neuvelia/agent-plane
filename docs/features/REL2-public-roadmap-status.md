# REL2 - Public roadmap status feed

**Status:** draft
**Priority:** P1 (engineering enabler; depends on the public/private decision below)
**Target phase:** alongside REL1

## Problem

The landing page (`tarmind-landing`, section `#status`) shows a hand-written
ledger and roadmap rail. It is already stale: it says "14 of 15 done", Phase 1
"now" and `F1.8` "next", while the repository has implemented F1.8 and a large
part of Phase 2. Two hand-maintained copies of the same facts will always drift,
and a public page that claims "done only when acceptance criteria are covered"
must not overstate progress.

## Goal

The roadmap and feature status shown publicly are generated from the repository's
roadmap registry (ADR-0038), reviewed before they go live, and updated by a pull request in the
landing repository, with no manual copying.

## Non-goals

- Publishing PR titles, branch names, issue text, internal plans or dates.
  The public view shows Now / Next / Later, never delivery dates.
- A live API or a runtime fetch from the visitor's browser.
- Voting, comments or an issue-tracker UI (see "Wider sharing" in ADR-0031).
- Changing how specs are written; their `**Status:**` lines are not read.

## Source of truth

The roadmap registry is the only source (ADR-0038):
`docs/roadmap/features.yaml` supplies each entry's ID, title, phase, priority,
status and spec path; `docs/roadmap/phases.yaml` supplies each phase's ID, name,
goal, release label and exit status. `docs/roadmap.md` and the spec
`**Status:**` lines are informative and are not read.

## Functional requirements

1. `scripts/roadmapcheck` (the registry checker, no second generator) writes
   `docs/roadmap.json` from the registry with `-write`. The same input gives
   byte-identical output: items in registry order, phases by ID, two-space
   indentation, a trailing newline, no timestamps and no paths of the local
   machine. Strings are plain JSON strings (not HTML-encoded entities).
2. The file holds these fields and no others:
   - `schema_version`: `1`;
   - `phases[]`: `id`, `name`, `goal`, `release` (label only) and the derived
     `state` (`done | now | next | later`);
   - `items[]`: `id`, `title`, `phase`, `priority`, `status` and optional
     `spec_path` (a repository-relative path under `docs/features/`).

   Items are the registry entries of `kind: roadmap`. Derived entries are slices
   of a roadmap entry and are not published: a parent can be `done` while a
   derived slice is still open (for example F3.4 and F3.4a), and the feed does
   not show that. Enablers and future entries are not part of the roadmap and
   have no phase. A phase's state therefore follows from the items in the file
   and its exit status.

   `status` is the registry's own word: `not_started`, `in_progress`, `partial`,
   `done`, `diverged` (every criterion met, scope changed by an ADR) or
   `deferred`. The mapping is explicit, and a status without a public word is an
   error. Consumers must not show `partial`, `in_progress`, `not_started` or
   `deferred` as implemented, and must not present `diverged` as plain `done`.
3. Phase state is derived, not typed:
   - `done`: the phase's `exit_status` is `met`, it has at least one P0 item and
     every P0 item is `done` or `diverged`;
   - `now`: the first phase (by ID) that is not `done` and has an item that is
     `in_progress`, `partial`, `done` or `diverged`;
   - `next`: the first phase after `now` that is not `done`; without a `now`
     phase, the first phase that is not `done`;
   - `later`: every other phase.
4. The checker rejects: an unknown status value, a duplicate ID, a `done` or
   `diverged` entry with an open or unproven criterion (or with neither criteria
   nor evidence), a spec that does not exist, an entry whose spec is not `docs/features/<id>-*.md` (a
   derived entry may use its parent's spec), a spec file in `docs/features/`
   (other than `README.md` and `_template.md`) whose ID is not in the registry,
   and a roadmap entry whose phase is not in `phases.yaml`. Errors name the file
   and the entry, with the line of a registry entry for the status, duplicate and
   spec cases. A registry with errors is not written to the feed.
5. `make roadmap` regenerates the file; `make check` fails if the committed file
   is stale (the same pattern as `STATUS.md`).
6. A workflow in this repository, on push to `main` that changes the feed,
   notifies the landing repository (mechanism in ADR-0031). The landing
   repository opens a pull request that updates its copy of the file; a human
   merges it. No direct push to the landing `main`.
7. The landing build renders the ledger, the rail and (new) a `/roadmap/` page from
   that file at build time, using the same marker pattern as the changelog
   (`<!-- @roadmap ... -->`). The page works without JavaScript. Counts, progress
   bar and "done / next" pills come from the data.
8. The landing build fails when the file is missing, has an unknown
   `schema_version`, or contradicts itself (for example a `done` phase containing a
   P0 item that is neither `done` nor `diverged`).

## Data / API contracts affected

- New public contract: `docs/roadmap.json` (versioned schema).
- Spec file naming: `<id>-*.md`, checked against the registry.
- No runtime, graph, event or CLI change.

## Failure behavior

- Stale or invalid feed: landing keeps its last good copy (the sync PR is not
  merged; CI on the landing repository fails the PR with the validation error).
- Notification failure: the landing repository also syncs on a daily schedule and on
  manual dispatch, so a missed notification delays updates by at most a day.
- Status disagreement (a registry change sits in an open PR): the feed follows the
  merged registry on `main`; open PRs never change public status.

## Acceptance criteria

The registry entry `REL2` tracks these as `REL2-AC1` to `REL2-AC10`, in order.

- [x] Running the generator twice yields identical bytes; it contains no time or path
      of the local machine.
- [x] Each rejection case in requirement 4 has a test with the exact error text.
- [x] `make check` fails when a registry change that affects the feed is committed
      without regenerating the file.
- [x] The file holds only the fields and entries of requirement 2: a fixture's notes,
      criterion texts, divergences, issue numbers, decisions and evidence do not
      appear in it.
- [x] Statuses are mapped, and phase states derived, as in requirements 2 and 3.
- [ ] Given the current `main`, the generator output matches an independently
      written expectation for phase states (Phases 0 to 2 done, Phase 3 now,
      Phase 4 next, Phases 5 and 6 later) reviewed by a human once.
- [ ] A status change merged to `main` produces a landing pull request containing
      only the data file change, within 10 minutes of the merge.
- [ ] The landing build renders the ledger count and progress bar from the data;
      changing one item from `done` to `in_progress` in a test fixture changes the
      count, the pill, the bar value and `aria-valuenow`.
- [ ] The rendered `/roadmap/` page has no script requirement and passes the
      landing repository's existing contrast and lint checks.
- [ ] The cross-repository credential is scoped to one repository and one permission
      set (pull requests and contents on the landing repository only), and is
      absent from logs.

## Required tests

- Unit: status mapping, phase-state derivation, allow-list, rejection cases.
- Integration: the committed `docs/roadmap.json` equals the output for the
  repository's real registry.
- Landing: renderer tests with fixtures (as `vite/changelog.test.ts`), build failure
  on invalid data.

## Security / trust considerations

The feed is public output derived from repository text (names and goals). The
generator exports only allow-listed fields as JSON strings; the landing renderer
must treat every string as text and escape it, not insert it as HTML. Secrets, internal URLs, branch names and
PR content must never enter the file. The sync credential is a fine-grained token
or GitHub App installation limited to the landing repository.

## Observability

The sync workflow logs the feed hash and item counts per status. The landing PR
body lists changed items (ID, old status, new status).

## Open questions

1. Resolved: the public source repository is `Neuvelia/tarmind` (this repository,
   renamed); the landing repository is private. The landing pulls the public file
   without a read credential and opens its sync PR with its own workflow token, so
   the cross-repository secret is not needed for the pull model.
2. Resolved: pull on a schedule and on manual dispatch (ADR-0031); an optional
   push-style nudge needs a token and is deferred.
3. **Open (owner's decision):** what shows as "Known limit" on the landing: a
   per-entry public note, a fixed platform statement (Windows), both or neither?
   Schema version 1 has no such field; an optional `public_note` can be added once
   this is decided. The decision should also cover:
   - Windows: F3.4 is published as `done` while its slice F3.4a (Windows
     process-tree termination) is `in_progress` and not published;
   - how to label `diverged`: for example F2.9 is titled "Local Run History +
     SQLite" but the history is stored as JSONL (ADR-0027).

## Out of scope for this iteration

Dates and release targets on the public roadmap; per-feature progress percentages;
usage statistics; an RSS feed of status changes (can reuse the landing changelog).
