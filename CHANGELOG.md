# Changelog

There is no release yet, so everything here is unreleased. The full history is in Git, and the state of
each feature is in [docs/roadmap/STATUS.md](docs/roadmap/STATUS.md).

## Unreleased

- `runs show` and the desktop run inspector show the input tokens, output tokens and cost of every Agent call,
  with totals per step and, for tokens, per run. Unknown is never shown as 0, and a partial total says so.
  The Usage section of the inspector appears only when something was reported.
- The event log records the tokens and cost an agent reports for every attempt, also a rejected or failed one,
  without `--record-values` (`usage_recorded`, event schema 29, ADR-0107), and the run export reads it. An older
  Tarmind cannot read such a log. No installed agent adapter reports usage yet, so real runs show none.
- Before `runs resume` retries a step that has a secret and works in a shared folder, it searches the changed,
  untracked and ignored files there for the secret. In enforce mode a hit, or a folder that cannot be searched,
  refuses the resume before anything is written (`E_RESUME_SECRET_SEARCH`): the run stays interrupted and keeps its
  accepted work; remove the secret from the named files, a project `.env` included, and resume again. In audit mode a hit
  is recorded and the step runs. The search covers the files of the work tree, the newest first up to a bound; it is
  reported as incomplete when more files are there, the start commit is unknown, `HEAD` is not that commit, or the index
  holds other content (ADR-0029, amendment of 2026-12-31, accepted on 2027-01-01).
- `tarmind runs artifact RUN_ID ARTIFACT_ID --output FILE` writes one stored artifact, such as a complete Shell
  log, to a file after checking its size and hash. `runs show` now starts each artifact line with the ID.
- `runs export` and `diagnostics` now also refuse an `--output` inside the store when `--store-dir` is empty or
  holds `..` after a link, and `runs export` also when the run's directory is a link.
- Settings, Recording in the desktop app says next to each switch, always visible, what it stores unredacted; the
  longer text is behind the "?". A switch that is on but not active names the variables that were not set when
  Tarmind started. Save messages appear at the top centre, no longer over the switches.
- Resume ends a run as `failed` (`graph_output`) when a graph output reads a step whose value was not stored, also
  while other steps are unfinished, and starts none of them. Before, every resume was refused and the run could not
  be removed (ADR-0070, amendment of 2026-12-31).
- Workspace isolation on Windows and macOS refuses, before the run starts, a commit with files or folders whose
  names differ only by letter case when the disk of the worktree folder cannot hold both (`case_collision`).
  The message says how to rename one of them without losing a file.
  On macOS the proof of a `golden_patch` refuses such a commit too, also without isolation.
- Behaviour change: `policy.human_gate_at: L3` now counts `network: on` as L3, as the approval panel already
  did. Such a graph no longer validates or runs when it has an Agent or Shell node with `network: on` (set on
  the node or in `policy.defaults`) that no Human node covers: add a Human node that depends on its result. A
  stored run of such a graph cannot be resumed, also one waiting for approval, and its finished work is not
  carried over to the new run. Finish such runs before the upgrade, or with the earlier version
  (ADR-0078 amendment of 2026-12-31, accepted on 2027-01-01).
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
