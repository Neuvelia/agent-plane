# ADR-0102 - Desktop project shortcuts and icon navigation

**Status:** proposed
**Date:** 2026-12-31
**Feature:** F2.5j, F2.5f

## Context

People want to switch between local projects while keeping the main actions
and settings within reach. Runs already has a repository filter.

## Decision

Refine ADR-0084 and the sidebar layout in F2.5b and F2.5c. Keep actions in
a fixed icon column with labels on hover and keyboard focus. Keep Settings
and the local avatar at the bottom. The profile menu shows the full name.
Use neutral dark surfaces with the existing accent and light theme.

The adjacent column lists projects from run history using the Runs repository
keys and labels. Selecting a project opens Runs with just that repository
selected. All projects resets the filters. Keep unassigned runs accessible.
Recent and Later remain independent. Project management stays deferred.
Settings searches its section names locally, preserving the active pane.

## Consequences and alternatives

A global project scope would need rules for approvals and unsaved editor work.
These shortcuts only filter Runs. Repositories without history have no shortcut.
No new permissions, persistence, execution events or API calls are required.

## Validation

Shell, settings and runs-list tests, ReturnToHistory, browser stories in both
themes and keyboard navigation.
