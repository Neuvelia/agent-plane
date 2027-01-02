# REL1 - Release engineering (alpha binaries and desktop installers)

**Status:** in progress: first step (local unsigned macOS arm64 `.dmg`, #384), the public documents (#502) and the commit and date in `version` (#503) implemented, actions pinned by commit (#501); the CLI release (fifth step, #503) implemented but not yet run by a real tag; of the desktop packages (sixth step) the Linux AppImage and `.deb` build locally, unpublished; both macOS architectures have build targets and advisory CI checks, with release jobs still open
**Priority:** P0 for the first public preview (not a roadmap F-ID; see "Roadmap placement")
**Target phase:** between v0.3 (Local IDE) and v0.4 (Local Production Ready)

## Roadmap placement

The product roadmap (F0-F6) has no feature for packaging, signing, versioning or
publishing. F2.11 (onboarding, capability detection) is the nearest and only
covers first run, not distribution. REL1 is an engineering enabler, not a product
phase. It adds no execution behavior and must not change graph, event or run
semantics.

## Problem

Tarmind builds only from source. `LICENSE` exists (PolyForm Noncommercial 1.0.0); there is no release tag, the
version is a constant (`0.0.0-dev` in `internal/version`), nothing builds
archives, and the desktop app cannot run outside a checkout: `desktop/electron/main.cjs`
looks for `bin/tarmind` next to the repository (or in `TARMIND_BIN`), so a
packaged app would not find its engine. Nobody outside the repository can install it.

Since the first step (#384, below) the version is a link-time variable (still
`0.0.0-dev` in a plain build) and `make desktop-package` builds a local macOS
arm64 `.dmg` whose app runs the engine from its own resources; there is still no
tag and nothing to download. The release workflow came with the fifth step.

## Goal

A maintainer pushes a version tag and gets, without manual steps, a draft GitHub
Release with verifiable CLI archives and unsigned desktop installers for the
platforms that the engine really supports, plus a documented install path and an
honest statement of limits.

## Non-goals

- Code signing, Apple notarization, Windows signing certificates (a later step;
  alpha artifacts are explicitly unsigned).
- Auto-update. An updater is network egress that the user did not ask for.
- Package managers (Homebrew tap, winget, apt/rpm repositories), Docker image.
- Any other desktop shell. Electron is the decided shell (ADR-0030).
- Bundling Git or the Codex CLI. They stay external prerequisites.
- Any cloud service, account, telemetry or crash reporting.
- Windows artifacts, until the Windows gaps below are closed.

## Prerequisite: rename to `tarmind` (done, ADR-0092)

The code was written under the working name AgentPlane (`agentplane`). Public
artifacts use the product name Tarmind, and a bundle id and an installed command are
expensive to change once users have them, so everything was renamed before the first
tag, in one change without behavior changes (#500):

- the command and binary `tarmind`, `cmd/tarmind`, and the Go module path
  `github.com/Neuvelia/tarmind`;
- the environment variables `TARMIND_*`, including `TARMIND_ATTEMPT`, which Shell
  nodes and loop checks see;
- the default run store `.tarmind/runs`, the Git refs `refs/tarmind/<run>/...`, the
  worktree and temporary-file prefixes and the author of the engine's commits;
- the desktop package `tarmind-desktop` with its `userData` directory, the app and
  image name Tarmind, the preload bridge and the `localStorage` keys;
- living docs, prompts, examples, scripts and workflows.

There are no aliases for old names, nothing is migrated and nothing announces it, because
nobody used the product yet; ADR-0092 lists what that means for old data and scripts. The
desktop's Codex path variable was removed instead of renamed (#544). Event and graph schema versions did not change. ADRs before ADR-0092,
validation records, audits, plans and experiment logs keep the name they were written
with. `internal/archtest` fails when the old name comes back anywhere else.

The GitHub repository is renamed by the owner after this change is merged.

## Supported platforms for the first release

Linux (amd64, arm64) and macOS (arm64, amd64), for the CLI and for the desktop app
(owner, 2026-12-29, #503 D1 = C). Windows is not a supported platform: Agent nodes and `runs resume` do not work there, and no validation record covers a run on Windows.
The Agent adapters fail closed there by design (`internal/agent/codex/adapter.go`,
`internal/agent/cliproc/detect.go`). A Windows
release is allowed only after a feature spec defines Windows process-tree
termination and the CI Windows job is green. Until then no Windows binary or
installer is published, and public copy must not claim Windows support.

## Owner decisions for the first release (2026-12-29)

- **Targets (#503 D1 = C).** The first release has everything in this spec: the CLI and the
  desktop app for macOS (arm64 and amd64, `.dmg`) and Linux (amd64 and arm64, `AppImage`
  and `.deb`). A release with the CLI alone is therefore not the first release: the draft of
  the fifth step is not published before the sixth step adds the desktop packages.
- **macOS signing (#503 D2 = A).** The first alpha is unsigned (ad-hoc signature only), with
  the documented Gatekeeper steps, as ADR-0030 says.
- **Version (#503 D3 = A).** The first tag is `v0.1.0-alpha.1`, marked as a pre-release.
- **Linux desktop formats (2026-12-30).** The first alpha publishes only the `.deb` for the Linux desktop
  app, no AppImage (ADR-0098). The AppImage is still built and checked locally.
- **Visibility (#501 D1 = B).** The repository stays public. Requirement 1 used to forbid
  that before the license files exist; it now restricts published artifacts only.

These follow ADR-0030 and need no ADR of their own.

## Functional requirements

1. **License.** The repository is source-available under the PolyForm Noncommercial
   License 1.0.0 (`LICENSE`, with `Required Notice:` lines naming NEUVELIA sp. z o.o.
   and the commercial-license contact, plus `NOTICE`); owner decision, 2026-11-16.
   It is not an open-source license, and no public text may call Tarmind "open
   source" (use "source-available"). Commercial use needs a work license, as the
   landing terms and pricing already state. Release archives and installers include
   `LICENSE`, `NOTICE` and a generated `THIRD_PARTY_NOTICES`; the packaged desktop
   app also includes Electron's `LICENSE`, `LICENSES.chromium.html` and the Geist
   font licenses. A CI check fails when a dependency has a license that cannot be
   redistributed with this one. Because a published version cannot be re-licensed,
   no artifact may be published before this requirement is met for that artifact. The
   repository itself is public already and stays public (owner, 2026-12-29, #501 D1 = B);
   its source is covered by `LICENSE` and `NOTICE`.
2. **Version stamping.** `tarmind version` prints the semantic version from the
   release tag, the commit and the build date. Builds without stamping print
   `0.0.0-dev` as today. The values are injected at build time (`-ldflags -X`), not
   read from the network or the environment at run time. See "Fourth step" and, for the
   release tag as the source of the version, "Fifth step"; the desktop still takes its
   version from `desktop/package.json`.
3. **CLI archives.** For each supported target a release job builds a static binary
   (`CGO_ENABLED=0`, `-trimpath`) and packs `tarmind`, `LICENSE`, `NOTICE`,
   `THIRD_PARTY_NOTICES` and a short `README` into a `.tar.gz`. A `SHA256SUMS` file
   covers every artifact.
4. **Draft release.** A tag matching `v*` creates a draft GitHub Release with all
   artifacts and notes generated from a template that states the limits of requirement
   11. Publishing stays a manual maintainer action.
   Pre-release tags (`-alpha.N`, `-rc.N`) are marked as pre-releases.
5. **Desktop packaging.** The desktop app is packaged per target (macOS `.dmg`,
   Linux `AppImage` and `.deb`). The Go sidecar for the same target is copied into
   the package resources.
6. **Sidecar resolution.** In a packaged app the main process resolves the sidecar
   only from `process.resourcesPath`. The `TARMIND_BIN` override is honored only
   when the app is not packaged, so an environment variable cannot swap the engine
   of an installed app.
7. **Sidecar integrity.** The packaged app refuses to start a sidecar whose version
   differs from the app's own version, with an actionable error.
8. **Update behavior.** The app makes no network request on its own. A manual
   "check for updates" link may open the Releases page in the default browser.
9. **Supply chain.** Third-party actions are pinned by commit SHA. Workflow
   `permissions` default to read-only. Only the release job has `contents: write`.
   Release builds use `npm ci --ignore-scripts` for installs and fail on a changed
   lockfile. Artifacts get GitHub build-provenance attestations.
10. **Documentation.** `README.md` has an Install section (download, verify
    checksum, first run, macOS Gatekeeper and Linux AppImage steps for unsigned
    builds, prerequisites). `docs/release.md` is a maintainer runbook (cut a tag,
    what the workflow does, how to roll back by deleting a draft).
11. **Truthful limits.** The release notes template and the install docs state the
    current limits: nodes share one workspace unless a loop Agent or loop Shell unit
    opts in to `isolation: worktree` (F3.1, F3.1c; Linux and macOS, on Windows loop Shell units only; not a sandbox);
    an interrupted run can be resumed only if it was started with `--resumable`
    (F3.3; Linux and macOS; in the app with "Make runs resumable", F3.3a); unsigned builds; supported platforms.

12. **Contributions.** Outside contributions are accepted only after the author
    signs a Contributor License Agreement that lets the owner license the
    contribution commercially (a DCO does not). A workflow checks every pull
    request and never checks out or runs the pull request's code. Until the CLA
    exists, outside pull requests are not merged.
13. **Release environment.** Release secrets (signing keys, notarization and
    signing-service credentials, once signing is added) live only in a protected
    CI environment that admits tags only. Every platform job must pass before the
    release is published; no partially published release.
14. **Provider terms.** A document (`docs/provider-terms.md`) states how Tarmind
    starts third-party agent CLIs, that it does not bundle or resell them, that the
    user's own account and terms apply, and what each provider publishes about
    automated use. Vendor CLIs are never included in the installer.
15. **Electron hardening.** The packaged app turns off `runAsNode` and the
    `NODE_OPTIONS` and inspector switches, loads only from its ASAR with integrity
    validation, and keeps the existing context-isolation, sandbox and CSP rules.
    A test reads the package's fuse configuration.

## First step: local macOS arm64 package (#384)

Owner decisions of 2026-12-22 on #384: 1 = A (a local packaging target only, no
release workflow or tag, landing before the rename and renamed with
everything else), 2 = A (ADR-0030 accepted as written), 3 = A (macOS arm64 only).
This step implements requirements 5-7 for that one target:

- `make desktop-package` runs only on an Apple silicon Mac (it exits 2 elsewhere,
  because `hdiutil` makes the image). It builds the sidecar with `GOOS=darwin
  GOARCH=arm64 CGO_ENABLED=0 go build -trimpath` and the flags of
  `scripts/versionstamp <version>` (fourth step), then `npm ci --ignore-scripts`,
  the renderer build and `electron-builder --mac dmg --arm64 --publish never`
  (`desktop/electron-builder.cjs`). The output is
  `desktop/release/Tarmind-<version>-arm64.dmg` with `Tarmind.app`; the sidecar
  is `Contents/Resources/bin/tarmind`. `app.asar` holds only Electron main
  (`electron/*.cjs`, `electron/*.json`), the built renderer (`dist/`, without source
  maps), `package.json` and the Linux window icon.
- The app has an ad-hoc signature only (Apple silicon runs no unsigned code): no
  Developer ID, no hardened runtime, no notarization. It is "unsigned" in the sense
  of this spec. The bundle id is the decided `run.tarmind.desktop`; the app and
  image are named Tarmind. Electron's `userData` directory is
  `tarmind-desktop`, so the package and `npm start` share runs and
  settings.
- **Version.** There is no release tag yet. "The app's version" is the `version`
  field of `desktop/package.json` (`0.0.0` today), which Electron reports as
  `app.getVersion()`. `make desktop-package` stamps the sidecar with that value;
  "the sidecar's version" is the first line of `tarmind version`. A plain
  `go build` or `make build` still prints `0.0.0-dev`, so a packaged app refuses
  an engine from a plain build. Once release tags exist, requirement 2 replaces the
  source of both values with the tag.
- **Resolution and integrity.** When `app.isPackaged` is true, main resolves
  only `<process.resourcesPath>/bin/tarmind` (no environment variable is read,
  no `PATH` lookup) and, before every sidecar start, runs `tarmind version`
  with an empty environment and a 10 s bound. A different or unreadable version is
  refused with an error box naming the engine path, both versions and the fix
  (rebuild with `make desktop-package` or install again); the app then quits
  without starting the sidecar. An unpackaged app keeps `TARMIND_BIN` and the
  repository's `bin/tarmind` and checks no version.
- No network request is added and there is no updater.
- An advisory CI job, `desktop package (macos-arm64)`, runs the target on the
  macOS arm64 runner and checks the package (not a required check; it publishes
  and uploads nothing).

Acceptance criteria of this step (registry IDs; the list above stays the
acceptance of REL1 as a whole):

- REL1-AC1: `make desktop-package` on an Apple silicon Mac builds an unsigned macOS
  arm64 `.dmg` whose `Tarmind.app` holds the darwin/arm64 sidecar at
  `Contents/Resources/bin/tarmind`, reporting the app's version, and whose
  `app.asar` holds no sources, typings, tests, e2e, Storybook, source maps or
  `node_modules`; the package has no publish target and only the arm64 `dmg` target.
- REL1-AC2: in a packaged app main resolves the sidecar only from
  `process.resourcesPath`, also when `TARMIND_BIN` names another binary; a
  missing bundled sidecar is an error with no fallback; an unpackaged app keeps
  `TARMIND_BIN` and the repository default.
- REL1-AC3: a packaged app refuses a sidecar whose `version` output differs from
  the app's version or cannot be read, with an error naming the engine path, both
  versions and the fix, and starts no sidecar.
- REL1-AC4: `tarmind version` prints the version stamped at link time
  (`-X github.com/Neuvelia/tarmind/internal/version.current`) and `0.0.0-dev` without stamping.
- REL1-AC5: on an Apple silicon Mac the `.app` copied from the `.dmg` starts from the
  Finder or the Dock (after the one-time Gatekeeper approval for a quarantined
  copy) and runs its bundled sidecar; quitting it leaves no sidecar process; the
  root README documents the build, the approval steps and how provider keys reach a
  Dock-started app (read from the login shell, `launchctl setenv` as an override;
  ADR-0062 as amended by ADR-0080, F2.14a, #385).
- REL1-AC6: on Linux and Windows every session of the desktop app has the
  spellchecker off and no spellchecker languages, so Chromium downloads no Hunspell
  dictionary; macOS keeps the system spellchecker. The desktop e2e writes a
  Chromium net-log for every launch (it records the browser process's own requests,
  which a renderer request hook does not see) and fails when a launch left no log
  events or when any entry names a host other than `127.0.0.1`, `localhost` or
  `::1` in a request URL, a host lookup or a socket's remote address (#389).
- REL1-AC7: the package configuration implements requirement 15 with Electron
  fuses: `runAsNode`, `NODE_OPTIONS` and the inspector arguments off, the app
  loaded only from `app.asar`, ASAR integrity validation (macOS and Windows; Electron
  has none on Linux) on (ADR-0030, amendment 2026-12-26).

Observed while checking the first step on Linux (2026-12-22) and fixed by #389
(REL1-AC6): the unpacked Linux app, like `npm start`, connected to
`redirector.gvt1.com` at start. A net-log confirmed the cause: Chromium's
spellchecker fetching `https://redirector.gvt1.com/edgedl/chrome/dict/en-us-10-2.bdic`,
its only request outside loopback. `setSpellCheckerEnabled(false)` alone still
downloads; an empty language list stops it. Text fields have no spellchecking on
Linux and Windows (owner decision on #389); the macOS app uses the system
spellchecker.

## Second step: public documents (#502)

A user README with build-from-source instructions, `CONTRIBUTING.md` (outside pull
requests are not merged until a CLA exists, requirement 12), `SECURITY.md`,
`CHANGELOG.md`, a maintainer page `docs/release.md` that says only what can be done
today and what is missing, and `THIRD_PARTY_NOTICES`. Requirements 10 and 12 are
met only as far as that: there is nothing to download and no CLA check.

- REL1-AC8: `THIRD_PARTY_NOTICES` at the repository root, generated by
  `npm run notices` in `desktop/`, names every Go module `go.mod` requires and
  every production npm package of the lock file at its current version, with its
  license text; the desktop tests fail when a name or version is missing or stale,
  or an npm license text differs from the installed one.
  The packages do not include the file yet (requirement 1).

Still open from #502: `docs/provider-terms.md` and the CLA (text from the owner or a
lawyer), `CODE_OF_CONDUCT.md` (owner's choice of text), and turning on GitHub private
vulnerability reporting (owner, repository settings).

## Third step: actions pinned by commit (#501)

The first sentence of requirement 9, and nothing else of it: the release workflow, the
`npm ci` rules of a release build do not exist yet, the provenance attestation is written by
the release workflow but no run has produced one (REL1-AC15), and no
check covers workflow `permissions`.

- REL1-AC9: every `uses:` in a YAML file under `.github/` and in any composite action of
  the repository names a full 40-character commit SHA with the exact version in a comment
  on the same line (`# v4.3.1`), or is a local `./` path. A Go test in
  `internal/archtest` fails otherwise; it is part of `make check`, which CI runs when only
  a workflow file changes.

How to update a pin: `docs/development-workflow.md`, "CI matrix".

## Fourth step: commit and build date in `version` (#503, one item)

`tarmind version` prints the bare version on the first line. A build stamped with
them adds `commit: <full commit ID>` and `date: <UTC, RFC 3339, seconds>`, in that
order. An absent or empty value has no line, and an absent or empty version is
`0.0.0-dev`. The run metadata, the API and the diagnostics report keep the bare version.

`go run ./scripts/versionstamp VERSION` prints the linker flags. The date is the
commit's time or `SOURCE_DATE_EPOCH`, never the wall clock. A work tree with changed,
staged or untracked files that are not ignored gives `<commit>-dirty`. Sources without
their own `.git` get no commit, and a date only from `SOURCE_DATE_EPOCH`. An invalid
version or date, or a failing `git`, is an error and prints no flags. `make
desktop-package` uses it; `make build` and a plain `go build` stamp nothing.

- REL1-AC10: a build stamped through `scripts/versionstamp` prints the bare version,
  the commit and the build date on three lines, the date taken from the commit or
  `SOURCE_DATE_EPOCH` in UTC and a changed work tree marked `-dirty`; a value that was
  not stamped has no line; the packaged app compares only the first line.

## Fifth step: CLI release (#503, part a)

A `v*` tag builds the CLI archives and leaves them in a draft GitHub Release. The tool is
`go run ./scripts/release`; `make release-archives TAG=v0.1.0-alpha.1` runs it locally with
the Go toolchain of `go.mod` and writes the same bytes to `dist/`.

- **Tag.** `v` and a version of Semantic Versioning 2.0.0, for example `v0.1.0-alpha.1`. It is
  checked before anything is built. A version with a pre-release part is a pre-release.
  Build metadata (`+...`) is refused: two tags that differ only there are the same
  version, and GitHub changes `+` in asset names.
- **Archives.** `tarmind-<version>-<os>-<arch>.tar.gz` for linux and darwin, amd64 and
  arm64. Each holds one directory of the same name with `tarmind` (mode 0755) and `LICENSE`,
  `NOTICE`, `THIRD_PARTY_NOTICES` and `README` (mode 0644). `tarmind version` prints the
  tag's version, the commit and the date.
- **Reproducible.** The same commit, tag and toolchain give the same bytes, wherever the
  checkout is: `CGO_ENABLED=0`, `-trimpath`, no VCS stamp of the go command, a fixed
  environment, a fixed file order, owner 0:0, and the commit's time (or `SOURCE_DATE_EPOCH`)
  for every file. The tool refuses another Go version than the one in `go.mod` and a work
  tree with changes. It compiles and packs an export of the commit, so an ignored or
  unwatched file of the checkout never reaches an archive; a committed link is refused.
- **Checksums.** `SHA256SUMS` lists every archive in the format of `sha256sum -c`.
- **Workflow.** `.github/workflows/release.yml` starts only on a `v*` tag, without a Go build
  cache. `build` checks the tag, builds everything twice, the second time with an empty
  cache, and compares; `smoke` verifies, extracts and runs the archive on each
  of the four platforms (`scripts/release/smoke.sh`: `graph validate` and `run` of a
  three-node Shell graph, and a failing `run` that must exit 4); `attest` writes the
  build-provenance attestation; `release` creates the draft. Each needs the one before it, so one failed target
  stops the release before a draft exists. If uploading fails, the draft is deleted. A
  second release for the same tag is refused. Nothing publishes.
- **Permissions.** Read-only by default. Only `attest` has `id-token: write` and
  `attestations: write`; only `release` has `contents: write`. Neither checks out or runs
  repository code. The tag reaches a shell only through `env`.
- **Licenses.** `THIRD_PARTY_NOTICES` holds the full text of the Apache License 2.0, which
  `go.yaml.in/yaml/v3` only links to. A shipped npm package whose license is not on a
  fixed list, a Go module or font whose license text nobody has approved, or a font without a
  license file fails the desktop tests and stops `npm run notices`. Texts are approved by
  hash, so an upgrade that changes a license fails until a person has read it.

Acceptance criteria of this step:

- REL1-AC11: a tag that is not `v` plus a semantic version without build metadata is refused
  before anything is built; a pre-release version is recognised as one.
- REL1-AC12: each of the four archives holds exactly the five files above; the binary is
  static on Linux, built for its target, and prints the tag's version, the commit and its
  date; `SHA256SUMS` covers every archive and `sha256sum -c` accepts it.
- REL1-AC13: building one commit in two different directories gives byte-identical archives
  and `SHA256SUMS`; a changed work tree is refused, and files that Git does not show as
  changed do not reach the archives.
- REL1-AC14: a test fails unless `release.yml` starts only on `v*` tags, is read-only by
  default, gives write permissions only to `attest` and `release` as above, chains every
  job, puts no expression into a script and creates only a draft; its `attest`, `release` and
  `smoke` jobs are pinned and the second build is compared with the first; no other workflow may
  write contents; a failed upload leaves no draft.
- REL1-AC15: a pushed tag has produced a draft release with the archives, `SHA256SUMS`
  and a provenance attestation that `gh attestation verify` accepts, with the smoke test green on all
  four platforms. Only a real tag can show this.
- REL1-AC16: a shipped npm package, Go module or font without an accepted license fails a
  test, shown with a fixture, and `THIRD_PARTY_NOTICES` holds the Apache License text.

## Sixth step: desktop packages (#503, part b; task 1 done except CI)

- REL1-AC17: `electron-builder` builds a `.dmg` for macOS arm64 and for macOS amd64, and an
  `AppImage` and a `.deb` for Linux amd64 and arm64, each with the sidecar for the same target;
  app and sidecar take their version from the release tag.
- REL1-AC18: every desktop package holds `LICENSE`, `NOTICE`, `THIRD_PARTY_NOTICES`, the
  Geist font licenses, Electron's `LICENSE` and `LICENSES.chromium.html`; a test lists the
  package contents.
- REL1-AC19: on each platform CI installs or unpacks the package, starts it, and
  shows that the bundled sidecar listens on loopback only, that `TARMIND_BIN` is ignored,
  that the app reaches a running state and that quitting leaves no sidecar.
- REL1-AC20: a packet capture or proxy log of that smoke test shows no request outside
  loopback (requirement 8).
- REL1-AC21: `release.yml` builds the packages with `npm ci --ignore-scripts` and an unchanged
  lock file, and the same draft, `SHA256SUMS` and attestation cover them.
- REL1-AC22: `npm audit` reports no high advisory in the build tooling, and `govulncheck` runs
  in CI (both from #503).
- REL1-AC23: the README has download, checksum and first-start instructions for the published
  files (requirement 10), and no public text calls Tarmind open source or claims Windows.

Tasks, in this order; each can be its own pull request:

1. Build tooling: fix the `npm audit` findings and add `govulncheck` to CI (AC22).
2. Version: `electron-builder` and `scripts/versionstamp` take the version from the tag;
   `desktop/package.json` keeps `0.0.0` for local builds.
3. A test of the package contents (AC18). `LICENSE`, `NOTICE` and `THIRD_PARTY_NOTICES`, which
   holds the Geist licenses, are extra resources already, and `electron-builder` copies
   Electron's two files.
4. macOS amd64: a second architecture in `electron-builder.cjs` and `make desktop-package`,
   built and started on an Intel runner.
5. Linux `AppImage` and `.deb` on amd64 and arm64: metadata, the icon, and what the Chromium
   sandbox needs on the supported distributions. Never ship `--no-sandbox`.
6. The per-platform smoke test and the traffic capture (AC19, AC20).
7. Desktop jobs in `release.yml`: `SHA256SUMS`, attestation and draft cover all files (AC21).
8. README install section and the notes for AppImage and Gatekeeper (AC23), then the tag.

### macOS packages (tasks 2, 3, 4 and the smoke part of 6, 2026-12-30)

The sixth step extends the first step's Apple silicon target to Intel (#503 D1).
`make desktop-package` defaults to the host architecture and accepts
`ARCH=amd64` or `ARCH=arm64`. The app and engine share the same target and
version. Electron names Intel files `x64`. The two advisory macOS CI jobs
check each native build using the commands in [release.md](../release.md).

`mac-contents.cjs` checks a copy from the disk image. `mac-smoke.cjs` runs
that build using an isolated profile and a debugging pipe. It waits for the UI
and a capabilities response, checks the engine executable, parent process,
listener and version, then closes the window and checks process exit. This
checks the local listener only. AC20 still requires traffic capture.
The release workflow still produces CLI archives only.

### Instructions for users (task 8, 2026-12-30)

[docs/install.md](../install.md), linked from the top of the README, says which file is for which computer
and how to download, check, install and first start it, where data is stored, what has not been tried and
where to report. It is written for `v0.1.0-alpha.1` before that release exists and says so. With only the
`.deb` published for Linux it has no AppImage steps. Two tests keep it honest: its file names are the ones
the builds give, and the example graph it has a person write (the archives hold none) runs.

REL1-AC23 stays open until the files are published and the page's download, attestation and install steps
have been tried on them.

### Build tooling (task 1, 2026-12-29)

`npm audit` reported one high advisory (`tar`) and eight moderate findings (`glob`, `minimatch`, `semver`
and the `electron-builder` packages that depend on them), all in development dependencies. The fix it
suggested, `electron-builder` 26.0.20, was tried on a copy of the lock file: it reported 15 findings, one of
them critical. `electron-builder` therefore stays at 26.18.0, and `overrides` in `desktop/package.json`
raise only the affected packages, to exact versions:

| Override | Was | Locked range of the parent | Why this version |
| --- | --- | --- | --- |
| `tar@^7` to 8.1.12 | 7.5.24 | `^7` (`app-builder-lib`, `node-gyp` 12) | No 7.x release fixes the advisories. |
| `node-gyp@^12` to 13.2.0 | 12.4.0 | `^12.2.0` (`@electron/rebuild`) | `tar` 8 has a new stream API that `node-gyp` 12 does not use correctly; 13 is written for it. (`npmRebuild` is off, so packaging runs neither.) |
| `minimatch@^9`, `^10` to 11.0.14 | 9.0.9, 10.2.6 | `^9.0.3`, `^10.2.2`, `^10.2.5` | No 9.x or 10.x release fixes them. 3.x and 5.x are not affected and stay. |
| `glob@^13` to 14.0.9 | 13.0.7 | `^13.0.1` (Storybook's docgen plugin) | No 13.x release after 13.0.4 is unaffected, and going back to 13.0.4 would hold later fixes. |
| `semver@~7.7.3` to 7.8.6 | 7.7.4 | `~7.7.3` (`app-builder-lib`) | No 7.7.x release fixes it. |

Each override names the range it replaces, so another major version of the same package is never changed.

`tar` 8 leaves out a symbolic link whose target goes up again after a named part (`a/../b`), which 7.5.24
extracts, and `electron-builder` does not report it. It unpacks the tools for the `.dmg` and the AppImage this
way. So a real package of each kind has to be built and started with these versions before the first release.

The other lock file changes follow from these: `@isaacs/nonrecursive-glob-match` is new (needed by
`minimatch` 11); `abbrev`, `nopt`, `proc-log`, `which`, `undici` and `path-scurry` take the versions
`node-gyp` 13 and `glob` 14 ask for; `brace-expansion` 2, `balanced-match` 1, `minizlib`,
`@isaacs/fs-minipass`, `chownr` and `yallist` 5 are no longer needed. No shipped dependency changed, so
`THIRD_PARTY_NOTICES` is the same. `node-gyp` 13 needs Node.js 22.22.2, 24.15.0 or 26, and `tar` 8 needs
Node.js 22.

`desktop/test/tooling-versions.test.ts` keeps the lock file at or above the fixed versions without the
network. `make vuln` runs `govulncheck` 1.11.0 and `npm audit --audit-level=high`; with Go 1.26.12,
`govulncheck` found nothing for Linux and macOS.

Since 2026-12-30 the `known vulnerabilities` job of `ci.yml` runs `make vuln` on pushes to `main`, on manual
runs and on pull requests that change Go sources, `go.mod`, `go.sum`, the desktop `package.json` or lock file,
`Makefile` or `.github/`. It has no schedule and `release.yml` does not run it.
`internal/archtest` checks the job and the paths that select it.

### Linux packages (task 5 and, for Linux, tasks 2, 3 and 6; 2026-12-29)

`make desktop-package-linux ARCH=amd64` (or `arm64`) builds
`desktop/release/tarmind-desktop-<version>-linux-<arch>.AppImage` and `.deb`, unsigned; nothing
is published. It runs on Linux and cross-builds. ADR-0098 (proposed) records the sandbox
decisions.

- **Version.** With `TAG=v0.1.0-alpha.1` the app, its engine and the file names have that
  version (the tag is checked like a CLI release's); without it they have the version of
  `desktop/package.json`, `0.0.0`. `make desktop-package` takes it the same way. The `.deb`
  writes a pre-release as `0.1.0~alpha.1`, so it sorts before `0.1.0`.
- **Content.** Both formats hold Electron, `app.asar`, the sidecar in `resources/bin`, this
  repository's three license files in `resources/` and Electron's two beside the executable.
  The executable is `tarmind-desktop`, so it does not take the place of the CLI `tarmind`.
  The `.deb` installs to `/opt/Tarmind`, recommends Git and carries `NOTICE` as
  `/usr/share/doc/tarmind-desktop/copyright`. Every packaged file has mode 0644 or 0755,
  whatever the umask of the checkout was.
- **Sandbox.** No package passes a switch that weakens the Chromium sandbox, and a packaged
  app (every platform) refuses to start when the environment asks for no sandbox: main shows
  an error and exits with code 1 before any window or engine. A person who passes
  `--no-sandbox` turns the sandbox off; the app blocks neither that switch nor
  `--remote-debugging-port`. Where the system does not allow the sandbox, the app stops. On Ubuntu 24.04 the installed `.deb`
  has an AppArmor profile for it; the AppImage does not start there, and the answer is the
  `.deb`.
- **Maintainer scripts** (they run as root): electron-builder's own, read on 2026-12-29 and
  pinned by hash. `postinst` links `/usr/bin/tarmind-desktop` (update-alternatives), makes
  `chrome-sandbox` setuid root only when root cannot create a user namespace (else mode
  0755), refreshes the desktop and MIME databases and, with AppArmor, installs and loads
  `/etc/apparmor.d/tarmind-desktop` (unconfined plus `userns`). `postrm` removes the link and
  the profile. If loading the profile fails, `postinst` ends with that status and `dpkg`
  reports a failed installation.
- **Checks of a built package.** `node e2e/package-contents.cjs FILE...` (in `desktop/`)
  lists the content and refuses a missing or changed license file, a binary of another
  architecture, a file or directory that is setuid, setgid or writable by group or everyone,
  a file, directory or link that the check does not name, in a `.deb` an entry that does not
  belong to root, another AppArmor profile, another launcher or maintainer script, a sandbox
  switch and another version. A new file of an Electron upgrade has to be named first. `xvfb-run -a node e2e/package-smoke.cjs FILE` starts
  the app from the unpacked package and checks the engine (the bundled one, one listener on
  loopback, the app's version), that `TARMIND_BIN` is ignored, the renderer's seccomp filter
  and that quitting leaves no process. It then starts the app with an environment that asks for
  no sandbox and checks that no window, renderer or engine appears. `sh e2e/without-userns.sh APP` checks that the app
  stops where no user namespace can be created. `python3 -I e2e/netcapture.py -- COMMAND`
  runs the command in a network namespace with a dummy default route and fails on any
  packet to anything but loopback.

**What a build downloads.** Nothing else is fetched; `ELECTRON_MIRROR` and
`ELECTRON_BUILDER_BINARIES_MIRROR` change where from, and are not set by the make target.

| Download | From | Checked against |
| --- | --- | --- |
| npm packages of `desktop/package-lock.json` (`npm ci --ignore-scripts`) | npm registry | the lock file's `sha512` |
| Go modules of `go.mod` | the Go module proxy | `go.sum` |
| `electron-v45.8.2-linux-{x64,arm64}.zip` | GitHub releases of `electron/electron` | the release's `SHASUMS256.txt` (`@electron/get`) |
| `appimage-tools-runtime-20251108.tar.gz` (`appimage@1.0.3`) | GitHub releases of `electron-userland/electron-builder-binaries` | SHA-256 in `electron-builder`'s source |
| `fpm-1.17.0-ruby-3.4.3-linux-{amd64,arm64v8}.7z` (`fpm@2.1.4`, for the build host) | the same | the same |
| `7zip-linux-{x64,arm64}.tar.gz` (`7zip@1.0.0`, for the build host) | the same | the same |

The `.tar.gz` of the AppImage toolset holds four links `linux/<arch>/lib/libopenjp2.so` to a
link, which the unpacking of `electron-builder` leaves out with a warning it does not show
(`node-tar` 8.1.12, and 7.5.24 too). The build does not use them; the other entries of the
three toolsets unpack as listed.

**AppImage and publishing.** An AppImage is not published until the license notice of its
runtime exists (ADR-0098). The first alpha publishes only the `.deb` (owner, 2026-12-30).

**Not done.** The arm64 packages were built and inspected, but never started. No package has run on another distribution than Ubuntu 24.04 under
WSL2 (which does not restrict user namespaces) or on a real desktop session; the `.deb` has
not been installed, so its scripts have not run. The CI and release jobs need a change under
`.github/workflows`. The AppImage runtime has no license notice yet (ADR-0098).

## Left for later

Developer ID signing and notarization (a protected environment for the secrets,
requirement 13); the CLA and `docs/provider-terms.md` (requirements 12 and 14).

## Data / API contracts affected

- CLI: `tarmind version` output gains commit and build date (output format
  documented in the runbook; the first line stays the bare version for scripts).
- Desktop: sidecar lookup rules in the Electron main process (ADR-0021 trust
  boundary unchanged: the renderer still never sees the path).
- No graph schema, event schema, run store or HTTP API change.

## Failure behavior

- A tag whose version does not parse as semver fails the release job before any
  artifact is built.
- A failed build, test or checksum step on any target fails the whole release and
  leaves no draft.
- A missing or version-mismatched sidecar in the packaged app shows an error
  screen naming the expected and found versions; it does not fall back to a
  `PATH` lookup.
- A missing prerequisite (Git, Codex CLI) is reported by the existing capability
  report, not by the installer.

## Acceptance criteria

- [ ] `LICENSE` (PolyForm Noncommercial 1.0.0, official text plus `Required Notice:`
      lines), `NOTICE` and `THIRD_PARTY_NOTICES` exist and are present in every CLI
      archive and desktop package; the desktop package also contains Electron's
      `LICENSE` and `LICENSES.chromium.html` (test lists the package contents).
- [ ] A dependency with a non-redistributable license fails the license check (test
      with a fixture); a text search of README, docs and landing copy finds no claim
      that Tarmind is "open source".
- [x] Building the same tag twice produces byte-identical CLI binaries (compare
      SHA-256 in CI).
- [x] `tarmind version` from a release archive prints the tag's version; the
      same from a plain `go build` prints `0.0.0-dev`.
- [ ] A test tag on a branch produces a draft release with one archive per
      supported target and a `SHA256SUMS` that `sha256sum -c` accepts.
- [ ] On each supported OS, CI extracts the archive and runs `graph validate` and
      `run` on a three-node Shell example graph; exit codes match the CLI tests.
- [ ] On each supported OS, CI installs or unpacks the desktop package, starts it
      headlessly where possible, and asserts: the sidecar listens on loopback only,
      the app reaches a running state, and quitting leaves no sidecar process.
- [ ] With `TARMIND_BIN` set to a different binary, a packaged app still starts
      the bundled sidecar (test).
- [ ] A packaged app whose sidecar reports a different version shows the mismatch
      error and does not start runs (test).
- [ ] Observed with a packet capture or proxy log during the smoke test, the app
      makes no outbound request except to the loopback sidecar.
- [ ] Workflow lint passes: all third-party actions pinned by SHA; only the
      release job requests `contents: write`. (REL1-AC9 and REL1-AC14.)
- [ ] No Windows artifact is published and the README and release notes list
      supported platforms exactly as this spec does.

## Required tests

- Unit: version stamping and the `version` output format; semver tag parsing in the
  release script; sidecar path resolution for packaged and unpackaged cases
  (`desktop/test`).
- Integration: archive layout and checksum verification; reproducibility check.
- CLI/e2e: per-OS smoke of the extracted archive; per-OS packaged desktop smoke
  (extends `desktop/e2e/demo.cjs` to run against the package).

## Security / trust considerations

- Untrusted inputs: tag names, environment variables, release asset names, and the
  contents of any downloaded installer. Tag names are validated before use in
  shell commands; workflow expressions never interpolate untrusted text into `run:`.
- Unsigned artifacts are a real risk. Mitigations in alpha: checksums, provenance
  attestations, and instructions that never tell users to disable OS protections
  globally.
- The release job holds no secrets in alpha. When signing is added, keys must live
  in the CI secret store, never in the repository, and never in logs.
- A packaged app must not widen filesystem or process permissions compared with
  `make desktop-e2e` today.

## Observability

No runtime events change. The release workflow logs each artifact name, size and
SHA-256, and the attestation reference, as its audit trail.

## Open questions

1. Resolved: PolyForm Noncommercial 1.0.0 (see requirement 1). Resolved (owner,
   2026-12-29): `hello@neuvelia.com` is the one address for commercial licenses,
   security reports and everything else. Open: who prepares the CLA text (a lawyer should; do not copy another project's
   agreement); click-through bot or signed PDF; whether PolyForm Small Business is
   preferable (free for small companies) once pricing is final.
2. Resolved: the public repository is this one, renamed from `agent-plane` to
   `tarmind`. The landing repository stays private. The repository is public already and
   stays so (#501 D1 = B); the review of history and internal documents and the full
   secret scan are tracked in #501.
3. Resolved: bundle identifier `run.tarmind.desktop` (domain `tarmind.run`); app
   name Tarmind; binary `tarmind`.
4. Resolved: Electron (ADR-0030).
5. Resolved: the first release has all targets (#503 D1 = C), arm64 Linux included.

## Out of scope for this iteration

- Signing and notarization; Windows; auto-update; package managers; SBOM; an
  installer for Git/Codex; delta updates; release channels beyond pre-release vs
  release.
