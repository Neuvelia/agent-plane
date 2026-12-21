# ADR-0072 - Run inspector, revised: the run told as a story

**Status:** accepted (the owner accepted it on 2026-12-19, D2)
**Date:** 2026-11-29
**Amends:** F2.5 (live map as the inspector's first view), F2.6 (overview placement), F2.7 (node detail placement; FR4 attempt tabs, see the amendment of 2026-12-19)
**Feature:** F2.5g (`docs/features/F2.5g-run-inspector-revised.md`)

## Context

The run inspector stacked a graph card, a run summary, "what failed", a timeline, a node panel and
an event log on one page. Answering "why is this red and what did the agent change on each
attempt" meant reading four cards. The "Run inspector, revised" boards of the Tarmind design canvas
(failed light and dark, running light) tell the run as a story: a verdict with the next action, one
timeline of what happened with loop attempts nested, then the selected attempt in the order it
happened (changed, checked, told).

## Decision

1. The run inspector is full-bleed like the graph editor (F2.1b): its own 56px header row
   (breadcrumb, copyable run id, actions) replaces the global bar on that screen.
2. The verdict (headline, why line, meta) and "What happened" (steps in dependency order, attempts
   nested with a bar and the check's reason, the stop marker, the retry note) are pure views of the
   reduced events and the graph summary (`desktop/src/inspector/model.ts`). Nothing is parsed out of
   check reasons or output text; the reason is shown as recorded.
3. The selected attempt shows: the files it changed (recorded `attempt_diff` diffs when the run had
   `--record-diffs`, else the Git-observed paths), its check with evidence, and the feedback the next
   attempt received (the check's reason and the tail of its output) or would have received.
4. The desktop now reduces `attempt_diff` (event schema 12, ADR-0026) into the run view, per attempt,
   on an exact attempt match only, bounded to the engine's 256 files (patches arrive bounded by the
   engine, ADR-0026). The view model (`Attempt.diff`, `DiffFileView`) is the one F2.10 uses. This is the
   first desktop view of F2.8b diffs; no API, event or store change.
5. Nothing of F2.5/F2.6/F2.7/F2.8a is removed. The live graph with YAML/Split, the run summary,
   critical path, "what failed", node timeline and filters, and the event log move to one entry below
   the timeline, "Graph, timeline and events". Node facts, attempt input, activity and attempt compare
   are tabs of the selected attempt or step (Summary, Log, Values, Activity, Compare, Facts); the
   design draws Summary, Log and Values.
6. Actions: "Run again…" opens New run (the run holds no grant to its file, so the person picks the
   graph there); "Open a graph…" (drawn as "Open graph in editor" on the boards) opens the editor's
   file chooser for the same reason and is labelled for what it does; "Stop
   run…" is drawn while a run is going but is disabled with "Soon": there is no cancel route
   (ADR-0019 has none, and the API never gains a command endpoint without its own ADR).
7. View tabs are toggle buttons in a labelled group (`aria-pressed`), as the app's segmented controls,
   not ARIA tabs: the app's static a11y rule forbids faked widget roles.

## Alternatives considered

### Keep the graph card at the top and add the story below it

Pros: no change in where F2.5's map lives. Cons: the verdict is pushed below the fold; the canvas
note explicitly replaces the graph strip and node list with one timeline.

### Drop the overview cards

Pros: exactly the boards. Cons: removes accepted F2.6 criteria (critical path, filters, waits) and
F2.5's live map without a replacement; that would need its own decision.

## Consequences

- One extra row ("Graph, timeline and events") and three extra tabs that the boards do not draw.
- A run without `--record-diffs` shows paths without counts or contents and says so.
- Durations read like a clock (m:ss), as in the boards; under one second reads "<0:01".
- The connection indicator of the global bar is not shown on this screen; the inspector shows its
  own lost banner and verdict, and the indicator is back on any other screen.
- Security and privacy: patches and outputs are untrusted text, rendered as text only and bounded;
  nothing new leaves the main process.

## Amendment 2026-12-19: attempts on the timeline, checks in CheckCard (D1)

The owner accepted the differences of the revised inspector against F2.7 (owner decision 2026-12-19, D1 = A):

- F2.7 FR4 (attempt tabs) is replaced by selection on "What happened": each attempt is a row of the
  timeline with its number and outcome in text (`data-state`, the check's reason or Passed/Rejected,
  "Interrupted before its check"), and the chosen row carries `aria-current="step"`. Default selection is
  F2.5g FR4.
- `CheckResultView` is replaced by `CheckCard` (`desktop/src/inspector/parts.tsx`) for attempts and for
  standalone gates.
- `NodePanel` is removed. Its approval box and upstream context moved to `desktop/src/approvalBox.tsx`;
  the F2.6, F2.7, F2.8a and F2.10 evidence tests render the inspector's step and attempt detail
  (`desktop/src/inspector/Body.tsx`, `Detail.tsx`).

Note 2026-12-20: the owner decided that `CheckCard` keeps the F2.7 check facts that `CheckResultView`
showed: the check duration, the `changed_files_scope` mode, an undetermined observed count read as
"not determined" (never 0), and every recorded evidence item with its kind and source, including items
that carry nothing else (for example `json_predicate`). Here `CheckCard` departs from the boards.
