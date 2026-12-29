<!-- Notes of a draft release (REL1). The release workflow puts them above the
     generated list of changes. Keep them true for the version being released. -->

This is an early alpha for testing. It is not signed.

**Downloads.** One `.tar.gz` with the `tarmind` command per platform: Linux amd64 and arm64, macOS arm64
and amd64. `SHA256SUMS` lists their checksums, and each file has a GitHub build provenance attestation.
The README of the repository says how to verify a download. There is no desktop download.

**Limits.**

- Linux and macOS only. Windows is not a supported platform.
- Unsigned: macOS blocks a downloaded copy until you allow that one program. Do not turn Gatekeeper off.
- Steps share one workspace unless a loop Agent or loop Shell step opts in to `isolation: worktree`.
  That isolation is not a sandbox. Tarmind runs commands and agents with your user rights.
- An interrupted run can be resumed only if it was started with `--resumable`. The desktop app has no
  control for it.
- Graph, event and store formats may still change between alpha versions.

Tarmind is source-available under the PolyForm Noncommercial License 1.0.0, not open source.
