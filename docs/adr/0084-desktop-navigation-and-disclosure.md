# ADR-0084 - Desktop navigation and disclosure

**Status:** proposed
**Date:** 2026-12-22
**Feature:** F2.5j

## Context

The sidebar repeats the Inbox queue and gives permanent space to unavailable tools.
Opening a run from several screens takes the user to the same inspector. The
Runs breadcrumb always leads to the full list and loses the previous selection.

## Decision

Keep F2.5b's order and flat navigation. Make Recent and Later native disclosures,
with Later closed initially. The five most recent runs remain available, including
the read error state. This refines the presentation of F2.5b requirement 11.
Keep the F2.5g Runs breadcrumb. Add a contextual return action when entering from
an Inbox item, an approval or the graph editor. Carry only the originating list's
filters and selection identifiers on that route. Re-read all execution facts
on return and use each list's existing fallback when the item disappears.
Keep the editor draft under its existing owner. The sidebar, palette and
New run continue to open the inspector with Runs as the default destination.

## Alternatives considered

- Keeping hidden screens mounted would retain streams, focus targets and stale decisions.
- Global navigation history would also need rules for file grants and submitted forms.

## Consequences

The user can reduce duplicate information and resume a review after inspecting
a run. Unsubmitted comments, decisions held only while viewing the Inbox and
scroll offsets are scoped to a single screen visit. The Later entries cost one
extra click to view.

## Compatibility and migration

No new preferences, APIs, events, grants, state transitions or migration.

## Validation

Full-shell stories exercise return paths and native disclosures. The existing
Electron test opens Later before checking the inert entries.
