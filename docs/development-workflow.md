# Codex development workflow

## Objective

Use Codex as an implementer and reviewer inside a controlled engineering loop rather than as an unconstrained repository generator.

## Standard flow

```text
feature spec
    |
    v
Codex plan-only session
    |
    v
human plan review
    |
    v
isolated branch/worktree
    |
    v
Codex implementation session
    |
    v
deterministic checks
    |
    +---- fail ----> implementation correction
    |
    v
separate Codex review session
    |
    v
human diff review
    |
    v
merge
```

## Worktree setup

Example:

```bash
git switch main
git pull --ff-only
git worktree add ../tarmind-F0.1 -b codex/F0.1-graph-schema
cd ../tarmind-F0.1
```

Use one active feature per worktree when possible.

## Task continuity

For implementation work with more than a few steps, maintain a root
`TASKS.md` in that worktree. Keep it short: objective and branch; links to the
active spec and plan; a checklist of completed and remaining steps; the last
verification command and result; blockers; and the next concrete action.
Update it when a meaningful step finishes and before handing off or pausing.
When resuming, read the journal and compare it with `git status` and the current
branch before continuing. The journal is ignored by Git and stays local to the
worktree; it is not the feature spec, implementation plan, or PR description.
Do not record secrets, raw model output, or sensitive repository content.
Small one-step tasks do not need a journal.

## Planning session

Use `prompts/plan.md`.

The planning session should not edit files.

The plan must identify:

- current state;
- exact scope;
- files to change;
- contracts affected;
- tests;
- risks;
- ambiguous requirements.

Reject plans that silently add future roadmap features.

## Implementation session

Use `prompts/implement.md` after approving the plan.

The implementer should:

- make the smallest coherent change;
- add tests first or alongside behavior;
- run targeted tests during development;
- finish with `make check`;
- inspect the final diff;
- report limitations.

## Deterministic gate

`make check` is the minimum repository gate.

`make verify-changes` prints a read-only JSON inventory of local staged,
unstaged and non-ignored untracked paths. Each path has sorted `sources`, and
the document has `checks_executed: false`. A successful exit means the
inventory was collected; it does not mean tests were selected, run or passed.
This command is a foundation for later selective verification and does not
replace `make check`.

For changes under `desktop/`, also run `npm run check` there. CI reports the
Go lint, `make check`, full `go test -race ./...` and build in one Linux job,
and desktop `npm run check`, Electron e2e and Storybook smoke in another (see
"CI matrix"). For concurrency changes, run the affected race tests locally
before the full gate. Use `desktop/AGENTS.md` to choose the local browser story
smoke and Electron e2e for the affected behavior.

The `go` line of `go.mod` (Go 1.26, at a fixed patch release) is the minimum
toolchain; CI installs exactly that version. An older `go` with the default
`GOTOOLCHAIN=auto` downloads it. Raise the line when a later patch release
fixes the standard library. `golangci-lint` must be a build made
with Go 1.26 or newer, such as 2.16.0, here and in
`.github/workflows/ci.yml`: an older build refuses the module.

`make vuln` looks for known vulnerabilities in the Go code and the desktop lock file (REL1-AC22,
[release.md](release.md)). It needs the network, so it is not part of `make check`; CI runs it (see "CI
matrix").

A green check is necessary, not sufficient. Acceptance criteria still need human and reviewer inspection.

## CI matrix

CI runs only the jobs a change can fail. `.github/workflows/ci.yml` runs on pull requests, on pushes to `main` and on
manual runs (`workflow_dispatch`, any branch); a push to another branch runs
nothing. A draft pull request runs nothing either: every job skips until it
is marked ready for review, which starts a run (start the workflow by hand on
the branch for earlier feedback). A newer push to a pull request cancels its
older run; on `main` every run completes.

A `detect` job picks the jobs a pull request runs from the paths it changes. A
change made only of Markdown files runs none, except for `README.md`,
`docs/install.md` (read by the release tests) and files under `docs/roadmap/`,
`docs/features/` and `docs/adr/`, which `scripts/roadmapcheck` reads: those run the
Go jobs. The Go jobs (`check`, `cli tests`, `race` and `restricted check profile`) also run for any
other non-Markdown path outside `desktop/` and for `desktop/test/fixtures/`,
`desktop/src/agentVerification.json` and `desktop/electron/knownProviderEnv.json`,
which Go tests read. `desktop` and `desktop e2e` run for
`desktop/`, the sidecar sources (`cmd/`, `internal/`, `go.mod`, `go.sum`,
`Makefile`), `scripts/versionstamp/` (it stamps the packaged sidecar), `.agents/` and `.github/`. Pushes to `main`, manual runs and a
failed `detect` run every job. A skipped job counts as passed for a required
check.

`known vulnerabilities` runs `make vuln` for `.go` files, `go.mod`, `go.sum`, `desktop/package.json`,
`desktop/package-lock.json`, `Makefile` and `.github/`. There is no scheduled run, so an advisory published
later shows on the next such change, and can turn a pull request red that did not cause it.

The Linux Go evidence is split over runners that work at the same time. The tests of `cmd/tarmind`
are most of the time. Some call `t.Parallel`, but most set the environment or other process
state and therefore run one after another, so `scripts/cli-tests.sh` deals them out in three
shards. Together the jobs run every test of `make
check` and of `go test -race ./...`:

- `check (linux-x64)`: `golangci-lint` (findings new since the merge base, so it checks out the full
  history), `scripts/check.sh` without `cmd/tarmind` (`TARMIND_CLI_SHARDS=0`), `make build`, the
  namespace tests of `internal/adapter/confine` and `scripts/check-confinement.sh private` (F3.9f: the
  check profile with a private localhost). A lint failure does not stop the later steps.
- `restricted check profile (Ubuntu 24.04)`: `scripts/check-confinement.sh restricted` on `ubuntu-24.04`
  with the runner's own user namespace rule (F3.9f).
- `cli tests (linux-x64, n/3)`: the shard on the runner as it is, then again with network namespaces
  allowed and required (ADR-0096).
- `race (linux-x64, ...)`: the same three shards and all other packages with `-race`.

`check (macos-arm64)` (`macos-latest`) runs `scripts/check.sh` and `make build`; lint and `-race` stay
Linux-only. It is one job, because an account gets few macOS runners at once and all pull requests
share them; `TARMIND_CLI_SHARDS=3` runs the three shards as processes at the same time. In one
process `cmd/tarmind` passes the 10 minute limit of `go test` there. Linux and macOS are required
targets. Without `TARMIND_CLI_SHARDS`, `make check` uses three shards on Linux and macOS with at
least 4 CPUs, and otherwise runs one plain `go test ./...` with a limit of 15 minutes per package.

`.github/workflows/release.yml` runs only for a pushed `v*` tag and creates a draft release
([release.md](release.md)). Its scripts are tested by `make check`: `scripts/release` builds
all four CLI archives twice, which takes a minute or two without a build cache, and
`internal/archtest` checks the workflow file.

Actions of other repositories are pinned to a full commit SHA with the exact version in a
comment (`uses: actions/checkout@<sha> # v4.4.0`, REL1 requirement 9). `make check` fails
on a tag, a branch, a short SHA or a missing version; it does not compare the SHA with the
version, so check that yourself. To update a pin, read the commit of the new release from
the action's own repository:
`git ls-remote https://github.com/actions/checkout 'refs/tags/v4.4.0*'`. If a line ending
in `^{}` is listed, use its SHA: the other one is the tag object, not the commit.

Three desktop jobs run at the same time, each after `npm ci --ignore-scripts` with Node 24 and the npm
cache:

- `desktop`: `npm run check` (typecheck, reducer tests, build, Storybook build, bundle scan).
- `desktop e2e`: builds the app and `bin/tarmind`, installs the Playwright Chromium system
  dependencies (which also provide xvfb) and runs the real Electron app against the sidecar under
  `xvfb-run` (`e2e/demo.cjs`). Electron fetches its binary on first launch. A failure uploads
  `desktop/e2e-shots` as the `desktop-e2e-screenshots` artifact (kept 7 days).
- `desktop stories (dark)` and `(light)`: build Storybook and run its smoke (`npm run stories:test`)
  for one theme (`AP_STORIES_THEMES`), four stories at a time (`AP_STORIES_WORKERS` overrides). It
  waits for the fit-view fade only on React Flow stories. They run only when a pull request changes
  `desktop/`, `.agents/` or `.github/`, because stories use recorded fixtures and never start the
  sidecar.

A failed e2e fails its job. The Storybook smoke is not blocking: a failure shows as a failed step and a
warning, not a failed job. If the e2e flakes, capture a Playwright trace rather than retrying silently.

`desktop package (macos-arm64)` on `macos-latest` and `desktop package (macos-amd64)`
on `macos-15-intel` run on every push to `main`. A pull request runs them only when it changes what a
packaged app alone shows (the `package` lane of `detect`): the Electron main process, the packaging
configuration, the sidecar's version or `serve`, licences or `.github/`. Both are advisory
(`continue-on-error`). Each builds a native DMG, verifies the commit and checks
the installed copy's signature, licenses, archive, architecture and versions.
The smoke test checks the UI, the bundled engine's listener and shutdown.
On Apple silicon the job also starts
the app with `open` (LaunchServices, as the Finder or Dock does) with
`TARMIND_BIN=/usr/bin/false`, waits for the bundled sidecar's `serve`, quits
the app and expects no sidecar left. Then it starts a copy of the app whose
sidecar is a plain `go build` (`0.0.0-dev`) and expects the version error and
no `serve`. It publishes nothing, uploads no artifact and uses no secret.

`.github/workflows/ci-other-os.yml` runs `scripts/check.sh` on `windows-x64`
(`windows-latest`), only when started by hand on a branch (Actions,
`ci-other-os`, Run workflow). Windows is not a supported platform: Agent nodes and `runs resume` do not work there. The two PowerShell templates passed a [native CI run](https://github.com/Neuvelia/agent-plane/actions/runs/52764195198).
The job is manual because it has not been
observed green (below). The Windows jobs check out with LF line endings so
`gofmt -l` means the same on every OS. The desktop shell stays outside this
gate (`make desktop-check`).

The Go tests compile on every OS. A test that needs something Windows lacks
skips with a reason, using the test-only `internal/testenv` guards:
`RequireExecutable` for absolute Unix tool paths (`/usr/bin/git`, `/bin/sh`,
...), `RequireDarwinOrLinux` for components that reject other platforms by
design, and `RequireUnixPermissions` for permission-bit assertions. On Linux
and macOS nothing is skipped. Skips on Windows mark product work that waits
for an owner decision on native Windows support:

- Production code resolves Git from `PATH` (`gitlocate.ResolveGit`), but test helpers still start
  `/usr/bin/git`, so git-evidence and changed-files tests skip.
- The CLI adapters (Codex and the others) still accept only Darwin and Linux
  (`internal/agent/codex/adapter.go`). The shared process helper owns trees on
  Windows (F3.4a W6, fake CLI); the guard goes after the real Codex smoke (W8).
- The command Gate compares the two files in process on Windows (F3.4a), with
  no diff text. Tests that assert diff output or start `/usr/bin/diff`
  (`TestRealReadOnlyDiffDescriptorGreenRedAndBounded`, the diff lifecycle
  tests) skip on Windows; the Windows compare has its own tests.
- Shell process trees are owned by a Job Object (F3.4a, `internal/proctree`):
  cancelling a tree, a runner crash and an already exited child are tested on
  Windows. The CLI exit 130 on Ctrl+Break is tested natively
  (`TestBuiltBinaryInterruptCancelsRun`, `TestBuiltBinaryInterruptReportsInterruptReasonInJSON`);
  without a console the tests skip locally. On CI the tests allocate a console
  and fail if allocation fails.
  Still open there: `TestBuiltBinarySIGTERMCancelsRun` skips because SIGTERM
  cannot be sent to a process on Windows (Go raises it only on console close,
  logoff and shutdown), the broken-pipe tests skip because they use Unix
  signals, and the Codex smoke on Windows (above). The Windows process timeouts workflow
  also runs `go test -race` for the process helper, Shell, shared CLI helper and Codex
  with the runner's GCC and cgo (F3.4a Q2).
- Shell-node fixtures and `.agents/graphs/demo-vertical.yaml` start
  `/usr/bin/printf`, `/usr/bin/printenv` and `/bin/sh`.

Tests that cannot hold on Windows skip with a reason rather than fail:
`testenv.RequireUnixPermissions` and `testenv.HasUnixPermissions` for file-mode
assertions (`internal/api` save tests), and `testenv.SkipOnWindows` for
fixtures the platform cannot create (a file name with a newline, an invalid
UTF-8 argv byte in `scripts/verifychanges`). Path comparisons against a child's
working directory resolve both sides with `filepath.EvalSymlinks`, so 8.3 short
names (`RUNNER~1`) compare equal.

A local `go test ./...` on Windows (Go 1.27) passes with these guards. The
`windows-x64` job has not been observed green on a GitHub runner since they
landed; it stays manual-only until one run of that job is green.

## Review session

Start a fresh Codex session where practical.

Use `prompts/review.md` and ask for review-only work.

The reviewer should focus on:

- deviations from the feature spec;
- missing acceptance criteria;
- state-machine mistakes;
- concurrency hazards;
- scope expansion;
- unsafe process/path handling;
- missing failure tests;
- unnecessary abstractions;
- accidental coupling to future cloud/UI concerns.

## Human review

Review in this order:

1. feature spec;
2. implementation plan;
3. diff stat;
4. public types/contracts;
5. tests;
6. implementation hotspots;
7. actual check output.

The goal is not to manually re-read every line of boilerplate. The goal is to verify contract, architecture, evidence, and risk.

## After merge

Update `experiments/run-log.csv` for thesis/development measurements when the work is relevant to the study.

If implementation changed a durable architecture choice, ensure an ADR exists.
