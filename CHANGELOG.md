# Changelog

There is no release yet, so everything here is unreleased. The full history is in Git, and the state of
each feature is in [docs/roadmap/STATUS.md](docs/roadmap/STATUS.md).

## Unreleased

- Before `runs resume` retries a step that has a secret and works in a shared folder, it searches the changed,
  untracked and ignored files there for the secret. In enforce mode a hit blocks the step before it starts; in audit
  mode it is recorded. The search covers the files of the
  work tree, the newest first up to a bound; it is reported as incomplete when more files are there, the start commit is unknown, `HEAD` is not that commit, or the index
  holds other content.
- The desktop graph editor opens with template cards that draw each graph, a blank graph and the recent graphs
  (ADR-0104). Three templates are new: "AI writes missing tests", "AI updates your docs" and "Two AI reviews at
  once", whose two agents each work in their own copy of the last commit.
- An Agent node of the Claude Code, Cursor, Gemini, Grok, Copilot or OpenCode adapter can take the login key of
  that CLI from `config.secret_env`. The key needs no `--redact-env`, and a missing one stops the run before any
  step. An output of that step that holds the key is not accepted, so the step may feed another Agent step
  (ADR-0101). A secret is now also masked without its surrounding white space, for Shell steps too. How to give
  an agent its key, and what that protects: [docs/cli.md](docs/cli.md#give-an-agent-its-key).
- The desktop inspector shows secret assignments without offering a change; edit them in the graph file.
- The `--record-diffs` notice says that resolved secrets are masked too.
- [docs/install.md](docs/install.md) says how to download, check and first start the files of the first
  release. It was written before that release exists.
- A `v*` tag builds CLI archives for Linux and macOS (amd64 and arm64) with checksums and a provenance
  attestation, and leaves them in a draft GitHub release. No tag exists yet.
- `tarmind version` also prints the commit and the build date of a stamped build, on lines of their own after
  the version. A source build still prints only `0.0.0-dev`.
- The product, command and Go module are named Tarmind / `tarmind` (ADR-0092). Old names have no
  aliases.
- On Linux, `make desktop-package-linux` builds a local, unsigned AppImage and `.deb` of the desktop app for
  amd64 or arm64; arm64 was built and inspected, never started. No package switches the Chromium sandbox
  off. A person who passes `--no-sandbox` turns it off. Nothing is published.
- A packaged desktop app refuses to start when the environment asks for no sandbox.
- A local, unsigned `.dmg` of the desktop app can be built on an Apple silicon Mac with
  `make desktop-package`.
