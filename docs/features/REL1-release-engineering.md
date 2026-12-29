# REL1 - Release engineering (alpha binaries and desktop installers)

**Status:** in progress: first step (local unsigned macOS arm64 `.dmg`, #384), the public documents (#502), and from #503 the commit and date in `version` and the local CLI release archives implemented, actions pinned by commit (#501); the release workflow and the desktop downloads remain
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
tag, no release workflow and nothing to download.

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

Linux (amd64, arm64) and macOS (arm64, amd64). Windows is not a supported platform: Agent nodes and `runs resume` do not work there, and no validation record covers a run on Windows.
The Agent adapters fail closed there by design (`internal/agent/codex/adapter.go`,
`internal/agent/cliproc/detect.go`). A Windows
release is allowed only after a feature spec defines Windows process-tree
termination and the CI Windows job is green. Until then no Windows binary or
installer is published, and public copy must not claim Windows support.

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
   no artifact and no public repository may exist before this requirement is met.
2. **Version stamping.** `tarmind version` prints the semantic version from the
   release tag, the commit and the build date. Builds without stamping print
   `0.0.0-dev` as today. The values are injected at build time (`-ldflags -X`), not
   read from the network or the environment at run time. Done except for the release
   tag as the source of the version; see "Fourth step".
3. **CLI archives.** For each supported target a release job builds a static binary
   (`CGO_ENABLED=0`, `-trimpath`) and packs `tarmind`, `LICENSE` and a short
   `README` into a `.tar.gz`. A `SHA256SUMS` file covers every artifact.
4. **Draft release.** A tag matching `v*` creates a draft GitHub Release with all
   artifacts and generated notes. Publishing stays a manual maintainer action.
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
    opts in to `isolation: worktree` (F3.1, F3.1c; Linux and macOS; not a sandbox);
    an interrupted run can be resumed only if it was started with `--resumable`
    (F3.3; Linux and macOS; no desktop control); unsigned builds; supported platforms.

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
  The CLI archives and the desktop package include the file (REL1-AC11, REL1-AC15).

Still open from #502: `docs/provider-terms.md` and the CLA (text from the owner or a
lawyer), `CODE_OF_CONDUCT.md` (owner's choice of text), and turning on GitHub private
vulnerability reporting (owner, repository settings).

## Third step: actions pinned by commit (#501)

The first sentence of requirement 9, and nothing else of it: the release workflow, the
`npm ci` rules of a release build and the provenance attestations do not exist yet, and no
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

Left for later REL1 steps (still open above): the release workflow in the
repository; the desktop downloads of D1 (macOS arm64 and amd64 `.dmg`, Linux
`AppImage` and `.deb`); a universal macOS build; Developer ID signing and
notarization; the packet-capture check of requirement 8 in the release smoke
test. Observed while checking this step on Linux (2026-12-22) and fixed by #389
(REL1-AC6): the unpacked Linux app, like `npm start`, connected to
`redirector.gvt1.com` at start. A net-log confirmed the cause: Chromium's
spellchecker fetching `https://redirector.gvt1.com/edgedl/chrome/dict/en-us-10-2.bdic`,
its only request outside loopback. `setSpellCheckerEnabled(false)` alone still
downloads; an empty language list stops it. Text fields have no spellchecking on
Linux and Windows (owner decision on #389); the macOS app uses the system
spellchecker.

## Fifth step: CLI release archives (#503)

The owners decided on #503 on 2026-12-29: D1 = C (everything in REL1: the CLI for Linux amd64 and arm64
and macOS arm64 and amd64, and the desktop app for macOS arm64 and amd64 and as Linux `AppImage` and
`.deb`), D2 = A (the first alpha is unsigned), D3 = A (the first version is `v0.1.0-alpha.1`, marked as a
pre-release). This step is the CLI part. The desktop downloads of D1 are still open.

`make release-archives VERSION=<tag>` (`scripts/releasearchive`) builds what a release holds and publishes
nothing:

- The tag is `vMAJOR.MINOR.PATCH` with an optional pre-release part, without build metadata. The version
  stamped and named in files is the tag without `v`.
- The checkout is clean. The binaries are stamped with the flags of `scripts/versionstamp` (fourth step):
  the commit of `HEAD`, and as the date `SOURCE_DATE_EPOCH` or that commit's time, which the files in the
  archives carry too. The build reads a temporary export of that commit, so no other file of the checkout
  takes part.
- Each archive is `tarmind_<version>_<os>_<arch>.tar.gz` with one directory of the same name holding
  `tarmind`, `LICENSE`, `NOTICE`, `THIRD_PARTY_NOTICES` and `README.txt`, with the commit's time and no
  owner. `SHA256SUMS` lists all archives.
- The output directory is absent or empty. It gets files only when every platform built.

The release workflow runs the same command; `docs/release.md` is the runbook.

- REL1-AC11: the command writes one archive per CLI platform of D1 with the files above and fixed metadata,
  and a `SHA256SUMS` over them.
- REL1-AC12: two builds of one commit with one Go version are byte-identical, from any directory and
  whatever Go settings the shell or `go env -w` hold; the build date is `SOURCE_DATE_EPOCH` or the commit's; only the committed
  files are built, and a changed checkout is refused.
- REL1-AC13: a tag that is not a release tag fails before anything is built; a failed platform leaves no
  output; an output directory with files in it is refused and left as it is.
- REL1-AC14: `scripts/licensecheck`, part of `make check`, fails without network access on a shipped
  dependency whose license is not approved: the Go standard library and modules and the fonts of each family
  by the hash of a license text that was read, the npm packages and Electron by the license the lock file
  declares.
- REL1-AC15: the desktop package configuration puts `LICENSE`, `NOTICE` and `THIRD_PARTY_NOTICES` into the
  app's resources (Electron's own license files are retained there by `electron-builder`).
- REL1-AC16: `scripts/release-smoke.sh` passes on an extracted archive of its platform: the files, the
  version, `graph validate` and `run` of a three-node Shell graph.
- REL1-AC17: a `v*` tag creates a draft release with the archives, `SHA256SUMS` and provenance attestations,
  marked as a pre-release for `-alpha` and `-rc` versions; only that job can write.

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
- [ ] Building the same tag twice produces byte-identical CLI binaries (compare
      SHA-256 in CI).
- [ ] `tarmind version` from a release archive prints the tag's version; the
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
      release job requests `contents: write`. (The pinning half is REL1-AC9.)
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
   `tarmind`. The landing repository stays private. Before the visibility change:
   review the history and docs (audits, plans, prompts, thesis experiment data) and
   run a secret scan.
3. Resolved: bundle identifier `run.tarmind.desktop` (domain `tarmind.run`); app
   name Tarmind; binary `tarmind`.
4. Resolved: Electron (ADR-0030).
5. Resolved (owners, 2026-12-29): Linux and macOS on amd64 and arm64 (D1 = C).

## Out of scope for this iteration

- Signing and notarization; Windows; auto-update; package managers; SBOM; an
  installer for Git/Codex; delta updates; release channels beyond pre-release vs
  release.
