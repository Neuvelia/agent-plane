# REL1 manual macOS check: the packaged app from the .dmg

**Status: RUN, passed** (2026-12-22, by the repository owner on their own Apple silicon Mac).
**Gate for:** REL1-AC5 (`docs/features/REL1-release-engineering.md`, first step; owner decisions on #384).

## Steps

1. `make desktop-package` on the Mac, from a checkout of `main` after PR #386.
2. Open `desktop/release/AgentPlane-0.0.0-arm64.dmg` and copy `AgentPlane.app` to Applications.
3. Approve the unsigned app once in Gatekeeper, as the root README describes.
4. Start the app from the Dock.

## Result

The owner reported that the steps work: the app built, installed from the `.dmg` and started from the Dock.

## Covered elsewhere and not recorded here

- Quitting leaves no sidecar process, and the packaged app runs only its bundled `serve`: checked by the advisory
  CI job `desktop package (macos-arm64)` (PR #386), which starts the app with `open` and `AGENTPLANE_BIN=/usr/bin/false`.
- A copy built on the same Mac carries no quarantine attribute, so Gatekeeper may not have prompted. The first
  start of a copy downloaded from a release (quarantined) is checked again when REL1 publishes artifacts.
- Not recorded: the macOS version, the exact commit and whether Finder was tried as well as the Dock.
