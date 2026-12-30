# ADR-0098 - Linux desktop packages keep the Chromium sandbox

**Status:** proposed
**Date:** 2026-12-29

## Context

REL1 ships the desktop app on Linux as an AppImage and a `.deb` for amd64 and arm64 (#503).
Chromium builds its sandbox from unprivileged user namespaces, or from a setuid helper
(`chrome-sandbox`). Some distributions restrict those namespaces; Ubuntu 24.04 does it with
AppArmor. A setuid file inside an AppImage has no effect, because the image is mounted
`nosuid`.

`electron-builder` 26.18.0, with its default AppImage toolset, writes `--no-sandbox` into
the AppImage's `.desktop` file. With either toolset the `AppRun` script it generates adds
`--no-sandbox` when `unshare -Ur true` fails, and it has no option against that. It also
copies a set of shared libraries (libnotify, libappindicator, libindicator and others) into
every AppImage.

## Decision

1. No package switches the Chromium sandbox off, by default or as a fallback. Where the
   system does not let the app make its sandbox, the app does not start.
2. The AppImage uses the static runtime (`toolsets.appimage` `1.0.3`), which needs no
   libfuse2. Its `AppRun` is replaced by `desktop/linux/AppRun`, which only starts the app
   beside it and passes the arguments on.
3. The shared libraries of the toolset are left out: nothing would load them and no
   license notice covers them.
4. The `.deb` keeps electron-builder's maintainer scripts and AppArmor profile. They run as
   root; a test pins the SHA-256 of their templates, so a change is read before it ships.
   The profile gives `/opt/Tarmind/tarmind-desktop` the right to create user namespaces.
5. Where an AppImage cannot start, the documented answer is the `.deb`. No instruction
   tells a person to turn a protection of the system off.
6. A packaged app refuses to start when the environment asks for no sandbox
   (`ELECTRON_DISABLE_SANDBOX` is set, with any value, and the person did not pass
   `--no-sandbox` at that start). Electron's main process shows an error that names the
   variable and exits, before it opens a window or starts the engine. This holds for every
   packaged platform, macOS included: the variable is Electron's, not Linux's, and an app
   started there inherits it in the same way. A checkout is not affected.
7. The app blocks neither `--no-sandbox` nor `--remote-debugging-port`. Both are typed by
   the person, who can also run or change any file of the app; a block would stop nobody
   and would take away the only way to run in some containers, and the start test reads
   the app through the debugging port, on loopback.
8. An AppImage is not published until the license notice of its runtime exists. The first
   alpha publishes only the `.deb` for the Linux desktop app, no AppImage (owner, 2026-12-30).

## Alternatives considered

### The generated AppRun

Pros:

- No file of our own; the app starts everywhere.

Cons:

- It starts without the sandbox on exactly the systems that restrict user namespaces, and
  says nothing.

### Refuse `--no-sandbox` in the Electron main process

Pros:

- The app would never run without its sandbox.

Cons:

- It overrules what a person asked for at that start (decision 7). The environment
  variable is different (decision 6): it is inherited, and nobody asked at that start.
  The check for it runs in main, where no renderer exists yet; the main process of
  Chromium is not sandboxed in any case.

### An AppArmor profile for the AppImage

Pros:

- The AppImage would work on Ubuntu 24.04.

Cons:

- The app inside is mounted at a new random path at every start, and the image itself lies
  wherever the person put it, so there is no root-owned path to name. Not tested; no
  profile is published.

### Setuid `chrome-sandbox` in every installation

Pros:

- Works where user namespaces are off for ordinary users only.

Cons:

- A setuid root file where none is needed. The script electron-builder generates sets it
  only when root cannot create a user namespace either.

## Consequences

### Positive

- No package switches the sandbox off, and a packaged app refuses to start when the
  environment asks for no sandbox. A person who passes `--no-sandbox` turns it off.
- The AppImage holds only the app, Electron and the runtime.

### Negative / trade-offs

- The AppImage does not start on Ubuntu 24.04 and on other systems that restrict
  unprivileged user namespaces. The `.deb` does. While only the `.deb` is published, a
  distribution that cannot install one has no published desktop app.
- On a system that turns user namespaces off for ordinary users but not for root (a
  `kernel.unprivileged_userns_clone=0` setting), the installed `.deb` does not start either.
- Building the AppImage calls an internal function of the pinned `electron-builder` to get
  its toolset; an upgrade may need a change (a test loads it).
- The AppImage runtime (AppImage/type2-runtime 20251108) is third-party code inside the
  published file, and no notice of this repository covers it yet (REL1 requirement 1;
  decision 8). The first alpha therefore publishes only the `.deb`; publishing an AppImage
  later needs that notice with the license texts in it.
- While the sandbox is off because a person asked, the window does not say so.
- The arm64 packages were built and inspected, never started.

## Compatibility and migration

No graph, event, store or API change. The macOS package is unchanged.

## Validation

`desktop/test/package-config.test.ts`, `package-linux.test.ts` and
`sandbox-refusal.test.ts`, the content check
`desktop/e2e/package-contents.cjs`, the start test `desktop/e2e/package-smoke.cjs` and
`desktop/e2e/without-userns.sh`, which shows that a packaged app stops where no user
namespace can be created.
