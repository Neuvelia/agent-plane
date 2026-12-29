# Releasing

There is no release yet: no tag, no release workflow and nothing to download. The requirements are in
[REL1](features/REL1-release-engineering.md). This page says what can be done today and what is missing.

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

## What is missing

- A workflow that turns a `v*` tag into a draft GitHub Release, with release notes that state the limits
  of REL1 requirement 11.
- CLI archives for Linux and macOS, `SHA256SUMS`, build provenance and a reproducibility check.
- macOS x64 or universal and Linux `AppImage` and `.deb` packages.
- Developer ID signing and notarization.
- `LICENSE`, `NOTICE`, `THIRD_PARTY_NOTICES` and the font licenses inside the packages, and a check that
  fails on a license that cannot be redistributed.
- The full text of the Apache License 2.0 beside `THIRD_PARTY_NOTICES`, before a binary is distributed.
  `go.yaml.in/yaml/v3` is partly under that license and its own `LICENSE` file, which the notices repeat, only
  links to the text.
- Electron's `LICENSE` and `LICENSES.chromium.html` in the packages. `desktop/electron-builder.cjs` adds no
  license file of its own (its only extra resource is the engine), and no built package was inspected for
  the files Electron ships.
- A packet capture or proxy log in the release smoke test (requirement 8).
- Download and checksum instructions in the README.
- A Contributor License Agreement with its check, and `docs/provider-terms.md`.

Publishing a release stays a manual step of a maintainer.
