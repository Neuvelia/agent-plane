# ADR-0103 - Settings pages and desktop header

**Status:** proposed
**Date:** 2026-12-31
**Feature:** F2.5f, F2.5j

## Context

Scrolling through unrelated settings obscured the selected section. Separate
header heights left the editor and project list misaligned. The engine status
gave no access to adapter checks.

## Decision

Replace the F2.5f scroll position rule with one page per enabled section.
Focus the selected heading and keep recording drafts and pending saves above
the page. The Recording link opens that page directly.

Refine ADR-0102. Reserve an empty drag area over the sidebar. Use the same
inset background and 44px base height on the workspace headers. When controls
wrap, measure the toolbar and extend the drag area to its bottom edge.

Open a native popover from the engine status. Reuse the Agents settings
controls, report and explicit Connect action. The engine connection and each
adapter's detection status are separate facts.

## Consequences

The selected page only lives for the current Settings visit. The popover
reuses Settings state during that visit. On other screens it reads the report
on demand. A check uses the existing local capability probe. No automatic
connection, new permission, engine event or persistent preference is added.

## Validation

Test page isolation, draft retention, toolbar alignment, status expansion
and dismissal in the renderer and Electron.
