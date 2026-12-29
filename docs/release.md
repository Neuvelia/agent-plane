# Releasing

There is no release yet: no tag, no release workflow and nothing to download. The requirements are in
[REL1](features/REL1-release-engineering.md). This page says what can be done today and what is missing.

## What can be done today

Build the command from a clean checkout:

```bash
make build
./bin/tarmind version    # 0.0.0-dev
```

Stamp a version at link time:

```bash
go build -trimpath -ldflags "-X github.com/Neuvelia/tarmind/internal/version.current=1.2.3" -o bin/tarmind ./cmd/tarmind
./bin/tarmind version    # 1.2.3
```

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
- `version` output with commit and build date.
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
