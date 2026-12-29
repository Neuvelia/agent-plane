# Releasing

There is no release yet: no tag and nothing to download. The requirements are in
[REL1](features/REL1-release-engineering.md). This page says how a release is made and what is missing.

The first release is `v0.1.0-alpha.1`, a pre-release, unsigned: the CLI for Linux and macOS on amd64 and
arm64, and the desktop app for macOS arm64 and amd64 and as Linux `AppImage` and `.deb` (D1 = C, D2 = A and
D3 = A of #503). Only the CLI archives can be built this way today.

## Build the CLI archives locally

From a clean checkout, with no uncommitted or untracked file:

```bash
make release-archives VERSION=v0.1.0-alpha.1            # writes dist/
make release-archives VERSION=v0.1.0-alpha.1 OUT=/some/new/directory
```

The command publishes nothing and creates no tag. It writes `tarmind_<version>_<os>_<arch>.tar.gz` for the
four platforms and `SHA256SUMS`. It accepts only `vMAJOR.MINOR.PATCH` with an optional pre-release part,
refuses an output directory that is not empty, and leaves no output when one platform fails. It builds from a
temporary export of the commit, without the Go settings of `go env -w` (set `GOPROXY` or `GOMODCACHE` in the
shell if you need them). The binaries are stamped by `scripts/versionstamp` (see
[What can be done today](#what-can-be-done-today)). Two builds of one commit with the same Go version give the
same bytes.

Smoke test the archive of the machine you are on:

```bash
mkdir /tmp/smoke && tar -xzf dist/tarmind_0.1.0-alpha.1_linux_amd64.tar.gz -C /tmp/smoke
./scripts/release-smoke.sh /tmp/smoke/tarmind_0.1.0-alpha.1_linux_amd64 0.1.0-alpha.1
```

## Cut a release

This needs the release workflow, `.github/workflows/release.yml`. It is not in the repository yet: a
maintainer with the right to change workflows adds it first.

1. Check that `main` is green and that `docs/release-notes.md` and `CHANGELOG.md` are true for the version.
2. Tag the commit of `main` and push the tag:
   `git tag -a v0.1.0-alpha.1 -m "v0.1.0-alpha.1" && git push origin v0.1.0-alpha.1`.
3. The workflow checks that the tagged commit is on `main` and checks the tag, runs `scripts/check.sh`, builds the archives twice and compares them, runs
   the smoke test on Linux amd64 and macOS arm64, attests the files and creates a **draft** release. A
   version with `-alpha` or `-rc` is marked as a pre-release.
4. Read the draft. Download one archive, verify it as the [README](../README.md#from-a-release-archive)
   says, and publish the draft by hand.

To withdraw a draft, delete it on the Releases page; delete the tag too if the commit is wrong. A run that
failed created no release: if a draft is left over from a failed upload, delete it before running the
workflow again. Do not move a tag or replace the files of a published release: release the next version.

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

On an Apple silicon Mac, build the unsigned desktop package for local use:

```bash
make desktop-package     # desktop/release/Tarmind-<version>-arm64.dmg
```

The version is the `version` field of `desktop/package.json`. The advisory CI job
`desktop package (macos-arm64)` builds and checks the same package and uploads nothing.

After a change of dependencies, regenerate the third-party notices and commit the file:

```bash
cd desktop && npm ci --ignore-scripts && npm run notices
```

## Licenses

`LICENSE`, `NOTICE` and `THIRD_PARTY_NOTICES` are in every CLI archive and in the desktop package; the
package also holds Electron's `LICENSE.electron.txt` and `LICENSES.chromium.html`, which `electron-builder`
retains.

`go run ./scripts/licensecheck`, part of `make check`, fails on a dependency whose license is not approved.
The license texts of the Go standard library, the modules built into the CLI and the bundled fonts must be
ones listed by hash in `scripts/licensecheck/approved.go`. The production npm packages and Electron are
checked by the license the lock file declares. It needs no network. After an upgrade that changes a text,
read the new one and add its hash; a new font family also needs an entry in `fonts.go`.

## What is missing

- The release workflow in the repository.
- The desktop downloads of D1: the version of `desktop/package.json` set from the tag; the macOS arm64 and
  amd64 `.dmg` and the Linux `AppImage` and `.deb` in the release.
- Developer ID signing and notarization.
- A smoke test on Linux arm64 and macOS amd64.
- A packet capture or proxy log in the release smoke test (requirement 8).
- A Go vulnerability check (`govulncheck`).
- A Contributor License Agreement with its check, and `docs/provider-terms.md`.

Publishing a release stays a manual step of a maintainer.
