# ADR-0105 - Collapsible side menu and framed content

**Status:** proposed
**Date:** 2026-12-31
**Feature:** F2.5j, F2.5b, F2.5f

## Context

New run sat at the top of the icon rail, where people look for a home screen. The
side menu beside the rail had no title and could not be hidden. Settings drew a second
section list next to it. The page had no edge of its own.

## Decision

Refine ADR-0102 and ADR-0103:

1. The icon rail starts with the Tarmind mark, which is not a control. Home, Runs,
   Approvals and Editor follow; Settings and the profile stay at the foot.
2. **Home** is the new name of the Inbox (F2.5b, ADR-0046). The screen, its route, its
   rules and its G I shortcut are unchanged.
3. The side menu has a collapse button, the title of the current screen with New run
   beside it, then the Projects, Recent runs and Later groups. Each group folds.
4. While Settings is open the menu holds the Settings sections instead of these groups.
5. Collapsing leaves only the icon rail. The expand button is then the first control of
   the page header, the editor toolbar and the run inspector bar. The Settings sections
   move back beside the page. New run stays available through its shortcut and Search.
6. The content panel slides over the menu in 260 ms; under reduced motion it moves at once.
   Only a toggle animates, never a window resize. On macOS the collapsed rail is 88px wide
   and the window buttons (60px on macOS 26) sit in its middle, clear of the panel. Windows
   and Linux have a native title bar and keep the 58px rail. macOS hides the buttons in full
   screen: the brand mark then moves to the top and the rail stays 58px. No CSS query reports
   that state, so main sends it one way as `ap:fullScreen`, a boolean and nothing else.
7. The header and the page share one bordered, rounded panel. Setup keeps the whole window.

The collapsed state is a new renderer preference, `tarmind.sideMenu` in `localStorage`,
as the theme is. This widens the F2.5j scope, which excluded new preferences. Without
storage the choice lasts for the session.

## Alternatives considered

- **Keep the state for the session only.** No new preference, but a person who works
  with the menu collapsed would collapse it after every start.
- **Different groups for every screen.** Projects and recent runs would move or vanish
  between screens. Only Settings has sections of its own today.

## Consequences

The header rows no longer line up with the side menu, so the measured header height of
ADR-0103 is removed. The documentation of earlier features still says Inbox for the
screen now named Home, and code identifiers and test ids keep `inbox`.

## Compatibility and migration

No event, API, permission or graph change. One new push-only IPC message, `ap:fullScreen`;
it widens the F2.5j scope, which excluded new IPC. A missing preference
means an open menu.

## Validation

Shell and side menu tests, workspace stories in both themes, and the Electron demo,
which collapses the menu and reloads the window.
