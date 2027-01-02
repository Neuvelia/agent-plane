# Releasing

There is no release yet: no tag and nothing to download. The requirements are in
[REL1](features/REL1-release-engineering.md). This page says what can be done today, how the release
workflow works, and what is missing.

The first release is `v0.1.0-alpha.1`, a pre-release, unsigned, and with the desktop packages for macOS and
Linux (owner, #503). Of the Linux desktop packages the first alpha publishes only the `.deb`, no AppImage
(owner, 2026-12-30). The desktop packages are not in the release workflow yet, so do not publish a draft that
has only the CLI. Users are told how to install in [install.md](install.md).

## What can be done today

Build the command from a clean checkout:

```bash
make build
./bin/tarmind version    # 0.0.0-dev
```

Stamp a version, the commit and the build date at link time:

```bash
ldflags="$(go run ./scripts/versionstamp 1.2.3)" &&
  go build -trimpath -ldflags "$ldflags" -o bin/tarmind ./cmd/tarmind
./bin/tarmind version
```

```text
1.2.3
commit: 0123456789abcdef0123456789abcdef01234567
date: 2026-12-29T10:11:12Z
```

- The first line is always the bare version. Scripts and the packaged desktop app compare that line only.
- `commit` is the full commit ID. It ends in `-dirty` when the work tree had changed, staged or untracked
  files; ignored files do not count. Do not publish such a build.
- `date` is in UTC. It is the time of the commit, or `SOURCE_DATE_EPOCH` when that is set, not the time of
  the build, so building a commit again gives the same value.
- A line is left out when its value was not stamped. Outside a Git checkout, such as in an unpacked source
  archive, `versionstamp` stamps the version, and the date only from `SOURCE_DATE_EPOCH`.

`make desktop-package` stamps its engine this way. `make build` and a plain `go build` stamp nothing.

On macOS, build for the host by default. To choose a target, pass `ARCH=amd64`
(Intel, file suffix `x64`) or `ARCH=arm64` (Apple silicon). The local version
defaults to `desktop/package.json`. To test a release version without publishing,
pass a tag as shown here.

```bash
make desktop-package TAG=v0.1.0-alpha.1
# On Intel, replace arm64 with x64 in the next line.
dmg=desktop/release/Tarmind-0.1.0-alpha.1-arm64.dmg
node desktop/e2e/mac-contents.cjs "$dmg"
node desktop/e2e/mac-smoke.cjs "$dmg" --version=0.1.0-alpha.1
```

Use these checks only on your own build. Both copy the app from a read-only
mount and execute code from it. Run them on the target architecture in a
desktop session. The first lists files and verifies the ad-hoc signature,
architectures, versions, licenses and renderer archive. The second runs the
app with a temporary profile, checks the renderer and engine, and closes it.
The advisory macOS CI jobs run both checks and upload nothing.

On Linux, build the unsigned desktop packages (AppImage and `.deb`), for the machine's
architecture or the other one:

```bash
make desktop-package-linux ARCH=amd64    # or arm64; TAG=v0.1.0-alpha.1 sets the version
cd desktop
node e2e/package-contents.cjs release/*.deb release/*.AppImage
xvfb-run -a node e2e/package-smoke.cjs release/tarmind-desktop-0.0.0-linux-amd64.deb
```

The first build downloads Electron and electron-builder's packaging tools from GitHub; the
list and how each is checked are in
[REL1](features/REL1-release-engineering.md), "Linux packages". The checks need `dpkg-deb`,
`unsquashfs` and `xvfb-run`. The packages are in `desktop/release/`; nothing is uploaded.
The amd64 packages pass these checks locally. The arm64 packages were built and inspected, but
never started.

The AppImage needs `fusermount` to mount itself (or `--appimage-extract-and-run`). On a system
that restricts unprivileged user namespaces, such as Ubuntu 24.04, the AppImage stops at
start because it cannot make its sandbox: use the `.deb`, which installs an AppArmor profile
for the app. Do not turn the sandbox or the restriction off.

No package switches the sandbox off, and a packaged app (on Linux and on macOS) refuses to
start when the environment asks for no sandbox. A person who passes `--no-sandbox` turns it
off.

An AppImage is not published until the license notice of its runtime exists (ADR-0098). The first
alpha publishes only the `.deb` (owner, 2026-12-30).

After a change of dependencies, regenerate the third-party notices and commit the file:

```bash
cd desktop && npm ci --ignore-scripts && npm run notices
```

The command and the desktop tests refuse a shipped dependency or font whose license nobody has accepted, also
when an upgrade changed the text. Read the license, then add it, or the hash from the message, to `desktop/scripts/license-policy.mjs`, or do not use the dependency.

## Check for known vulnerabilities

```bash
make vuln
```

It runs `govulncheck`, at the version pinned in the `Makefile`, for Linux and macOS with the Go release of
`go.mod`, and then `npm audit --audit-level=high` on the desktop lock file. It needs the network: module
names go to `vuln.go.dev` and the locked package list to the npm registry. `make check` does not run it; the
`known vulnerabilities` job of `.github/workflows/ci.yml` does.

The `overrides` in `desktop/package.json` raise packages that `electron-builder` locks below a fixed version
([REL1](features/REL1-release-engineering.md), "Build tooling"). After an `electron-builder` upgrade, remove
the ones it no longer needs and run `npm audit` again.

## Build the CLI archives locally

```bash
make release-archives TAG=v0.1.0-alpha.1
scripts/release/smoke.sh dist v0.1.0-alpha.1 "$(git rev-parse HEAD)"
```

This needs a clean checkout and an empty `dist/`. The tag does not have to exist, and none is created. The result
is one `tarmind-<version>-<os>-<arch>.tar.gz` for linux and darwin on amd64 and arm64, and
`SHA256SUMS`. The second command requires checksums for all four CLI archives, verifies them all
and runs the archive of your own platform.

Smoke checks all three lines of `tarmind version` against the tag and commit, including the UTC
committer date. For a local build with `SOURCE_DATE_EPOCH` or outside the source Git checkout,
pass the expected UTC date as a fourth argument in the form `2026-12-29T10:11:12Z`.

The tool builds from the files of the commit: ignored files and local changes that Git was told to skip are
not used.

The same commit and tag give the same bytes on every machine. For that the make target uses the exact Go version
of `go.mod` (the go command downloads it if needed), and the tool refuses another one.

A tag is `v` and a semantic version: `v0.1.0-alpha.1`, `v1.0.0-rc.1`, `v1.0.0`. A part after `-` makes it
a pre-release. Build metadata (`+...`) is refused.

## Preview release notes

`go run ./scripts/release notes TAG` lists the CLI archives, as the workflow does today.
To preview desktop notes too, use `go run ./scripts/release notes TAG DIRECTORY` with all four
CLI archives, two DMGs, two Debian packages and their combined `SHA256SUMS`. The command checks
names and hashes before printing anything, then lists the archive and the installer of each platform
in one table. Use a dedicated directory containing only those nine
files. The directory itself and its entries must not be symbolic links. Write any preview output
outside that directory. The check cannot verify provenance or publication. The desktop
workflow is still pending (#612), and the AppImage is excluded under ADR-0098.

When wiring up #612, run `scripts/release/smoke.sh` with the CLI-only `SHA256SUMS` before
assembling the combined manifest. End every checksum line in both manifests with LF.

## What the release workflow does

`.github/workflows/release.yml` runs only when a `v*` tag is pushed. **It has never run**: only a real tag starts it.

1. `build` checks the tag, builds the archives, builds them again with an empty cache and compares the bytes.
2. `smoke` checks and runs the archive on Linux amd64 and arm64 and on macOS arm64 and amd64.
   It compares `LICENSE`, `NOTICE` and `THIRD_PARTY_NOTICES` byte for byte with the tagged checkout
   before running the binary.
3. `attest` writes a build-provenance attestation for every file.
4. `release` creates a **draft** GitHub release with the archives, `SHA256SUMS` and the notes from
   `scripts/release/notes.tmpl`. A version with a pre-release part is marked as a pre-release.

Before the draft, `attest` runs `gh attestation verify` for each archive and `SHA256SUMS` against
the generated bundle, requiring this repository, workflow, tag ref and source commit. The downloaded
files still need the independent check below.

Any failure stops the run before a draft exists. If an upload fails, the draft is deleted. A run that is
cancelled, times out or loses its runner during the upload can leave a partial draft: delete it (see "Undo a
draft") before the next run, which refuses a second release for the tag. A second release for a tag is
refused. Nothing publishes.

## Cut a release

1. Choose a commit on `main` whose CI passed. The workflow does not repeat `make check`. Run `make vuln`
   on it: an advisory can be newer than the CI run.
2. Update `CHANGELOG.md` before that commit, not after the tag. Check [install.md](install.md) against the
   files the release will hold: its version, file names and "What has not been tried".
3. `git tag -a v0.1.0-alpha.1 -m "Tarmind 0.1.0-alpha.1" COMMIT && git push origin v0.1.0-alpha.1`
4. Wait for the workflow, open the draft, and download the files from it. Run `sha256sum -c SHA256SUMS` and
   `gh attestation verify FILE --repo Neuvelia/agent-plane
   --signer-workflow Neuvelia/agent-plane/.github/workflows/release.yml`, and compare with a local `make release-archives` of that commit.
5. Edit the notes if needed and publish by hand. Then change the "nothing is published" sentences of
   `install.md`, the README, `SECURITY.md` and `CHANGELOG.md`, and try the download links of `install.md`.

For a trial of the workflow use a version you will not publish, such as `v0.0.1-rc.1`. The draft and the tag can be
deleted afterwards. The attestation goes to a public transparency log and stays there.

## Undo a draft

```bash
gh release delete v0.1.0-alpha.1 --yes
git push --delete origin v0.1.0-alpha.1
git tag -d v0.1.0-alpha.1
```

Do this only before publishing. After that, never move or reuse a tag: fix the problem in a new version.

## What is missing

- A first run of the release workflow (REL1-AC15).
- Desktop packages in the release: macOS arm64 and amd64 `.dmg`, and the CI and release jobs for the Linux
  `AppImage` and `.deb`, which build and pass their checks locally on amd64 (REL1-AC17 to AC21).
- A license notice for the AppImage runtime. An AppImage is not published until it exists (ADR-0098); the
  first alpha publishes only the `.deb`.
- Developer ID signing and notarization.
- A packet capture in a CI or release run (REL1-AC20). `desktop/e2e/netcapture.py` was run locally on Linux.
- A check of [install.md](install.md) against published files (REL1-AC23): its download links, attestation
  command, `.deb` installation and macOS approval steps have not been tried on a release.
- A Contributor License Agreement with its check, and `docs/provider-terms.md`.

Publishing a release stays a manual step of a maintainer.
