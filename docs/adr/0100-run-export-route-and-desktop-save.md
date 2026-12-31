# ADR-0100 - Run export route and desktop save path

**Status:** accepted (owner, 2026-12-31, #740 D6 = A)
**Date:** 2026-12-30

## Context

ADR-0075 decision 6 deferred a `serve` route and a Run Inspector export button to F3.7c. Both need a new public
route on the loopback API (ADR-0019) and a new way for Electron main to write a file (today it writes only
granted graph files, through the engine, and its own settings).

## Decision

Implementation choices, accepted by the owner on 2026-12-31 (#740 D6 = A).

1. `GET /runs/{id}/export?format=json|csv` returns the export format v1 document with the bytes of
   `tarmind runs export`. One function in `cmd/tarmind` reads and renders for both; `internal/api` gets it as a
   seam (`Server.Export`), because delivery may not import the `runexport` adapter.
2. A running or starting run is 409 `run_running`. Other refusals follow the run reads that exist (404, 422). A
   run this server executes counts as running until its work returned, also where the platform has no run lock.
3. The route takes no path and writes nothing. The client saves the body.
4. In the desktop, Electron main fetches the document, opens the native save dialog and writes the file itself:
   a temporary file (0600) in the chosen directory, then a rename. It refuses a target inside its run store,
   comparing directory identity after resolving symlinks, as the command does. The renderer passes a run id and
   a format to a dedicated IPC channel and gets back a base name; the route is not on the renderer's generic
   allow-list.

## Alternatives considered

### The renderer downloads the body and saves it (blob link)

Pros:

- No file writing in main.

Cons:

- Needs the route on the renderer allow-list and a text bridge, which cannot promise exact bytes.
- No atomic write, no 0600 mode and no refusal of the run store.

### The engine writes the file (a POST with a destination path)

Pros:

- One write function, shared with the command.

Cons:

- A route that writes to a client-supplied path is a new write capability for every holder of the token.

## Consequences

### Positive

- Desktop users export without a terminal; local clients can read the same document.

### Negative / trade-offs

- The atomic write and the store check exist twice, in Go and in Electron main.
- The document is built in memory.

## Compatibility and migration

Additive: one route, one IPC channel. Format v1, the events, the store and the command are unchanged.

## Validation

The acceptance criteria of `docs/features/F3.7c-run-export-api-and-desktop.md`.
