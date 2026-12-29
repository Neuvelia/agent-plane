# Changelog

There is no release yet, so everything here is unreleased. The full history is in Git, and the state of
each feature is in [docs/roadmap/STATUS.md](docs/roadmap/STATUS.md).

## Unreleased

- `make release-archives VERSION=vX.Y.Z` builds the CLI archives for Linux and macOS with `SHA256SUMS`,
  reproducibly and without publishing anything.
- `tarmind version` prints the commit and build date after the version when the build carries them.
- The desktop package holds `LICENSE`, `NOTICE` and `THIRD_PARTY_NOTICES`, which now includes the full
  text of the Apache License 2.0.
- The product, command and Go module are named Tarmind / `tarmind` (ADR-0092). Old names have no
  aliases.
- A local, unsigned `.dmg` of the desktop app can be built on an Apple silicon Mac with
  `make desktop-package`.
