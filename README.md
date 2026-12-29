# Tarmind

Tarmind runs AI coding agents and ordinary commands as a graph on your own machine, checks what they
produce, and records every step. `--watch` shows the steps live, and a run can be saved and read again
later.

You describe the work in a YAML file: which steps exist, which data goes from one step to the next, which
deterministic check a step must pass, how many times it may retry, and where a person has to approve.
Tarmind runs independent steps in parallel, retries only the step that failed its check, and waits at
approval steps. It is not an agent framework: it starts agents that you have installed yourself.

Tarmind is in development and has no release yet. It needs no account and no cloud service.

## What you need

- Git, to get the source. Version 2.38 or newer if you use `isolation: worktree`.
- Go 1.26.12 or newer (the `go` line of `go.mod`). With Go's default `GOTOOLCHAIN=auto`, an older
  Go downloads the right version when you build.
- `make`.
- For the desktop app: Node.js 24, the version CI uses.
- For agent steps: the agent's own CLI, installed and signed in. The example below uses no agent.

## Platforms

Linux and macOS. Windows is not a supported platform: Agent nodes and `runs resume` do not work there, and no validation record covers a run on Windows.

## Install

There is no release yet, so today you [build from source](#build-from-source).

### From a release archive

Releases will appear on the [Releases page](https://github.com/Neuvelia/agent-plane/releases) as one
archive per platform, `tarmind_<version>_<os>_<arch>.tar.gz`, for `linux` and `darwin` (macOS) on `amd64`
(x86-64) and `arm64`, plus `SHA256SUMS`. A release needs no Go and no `make`. These steps apply once one
is published.

1. Download the archive of your platform and `SHA256SUMS` into one new directory.
2. Verify the download. Continue only if the line of your archive ends in `OK`:

   ```bash
   sha256sum --ignore-missing -c SHA256SUMS            # Linux
   shasum -a 256 --ignore-missing -c SHA256SUMS        # macOS
   ```

   With the GitHub CLI you can also check where the file was built:
   `gh attestation verify tarmind_<version>_<os>_<arch>.tar.gz --repo <owner>/<repository>`, with the owner
   and repository name from the address of the Releases page.
3. Extract it and run the program:

   ```bash
   tar -xzf tarmind_<version>_<os>_<arch>.tar.gz
   cd tarmind_<version>_<os>_<arch>
   ./tarmind version        # the version, the commit and the build date
   ./tarmind self-check
   ```

4. Optionally put it on your `PATH`, for example
   `mkdir -p ~/.local/bin && install -m 0755 tarmind ~/.local/bin/`.

The programs are not signed. On macOS a copy downloaded with a browser is quarantined and Gatekeeper
blocks it. After the checksum matched, allow that one program, either with
`xattr -d com.apple.quarantine ./tarmind`, or by starting it once and choosing **Open Anyway** in
**System Settings → Privacy & Security**. `xattr` reports an error when the program has no such mark, which
is harmless. Do not turn off Gatekeeper.

### Build from source

```bash
git clone https://github.com/Neuvelia/agent-plane.git tarmind
cd tarmind
make build
./bin/tarmind version     # prints 0.0.0-dev for a source build
./bin/tarmind self-check
```

## Five-minute example

[`.agents/graphs/demo-vertical.yaml`](.agents/graphs/demo-vertical.yaml) runs two shell steps in
parallel. A check rejects the first attempt of `flaky`, so that step alone runs again. Then a human step
waits for a decision before the last step runs. `--approve approve` gives the decision in advance
(`approve` is the step's name). `--watch` prints each step as it happens; without it the output appears
when the run ends. Run it from the repository root:

```bash
./bin/tarmind run .agents/graphs/demo-vertical.yaml --approve approve --watch --store-dir .tarmind/runs
```

The output of one run. IDs, times and the order of the lines of `fast` and `flaky`, which run at the same
time, differ from run to run:

```text
Run started: f73f14c9-fd5a-4edb-ba05-82f773aac7a0
fast ready
flaky ready
fast running
flaky running
flaky attempt 1/3 started: 89d83e42-82ea-42a5-a556-a4aa2c1e6afd
[fast stdout] fast branch done
[flaky stdout] {"ready":false}
fast succeeded 1ms
flaky gate flaky-ready: red (predicate mismatch)
  source=json_predicate path="" exit=absent stdout="" stderr="" omitted=0/0/0
flaky attempt 89d83e42-82ea-42a5-a556-a4aa2c1e6afd: rejected 1ms
flaky attempt 2/3 started: 16d21d75-d38d-49df-896f-c91518dd2585
[flaky stdout] {"ready":true}
flaky gate flaky-ready: green (check matched)
  source=json_predicate path="" exit=absent stdout="" stderr="" omitted=0/0/0
flaky attempt 16d21d75-d38d-49df-896f-c91518dd2585: accepted 1ms
flaky succeeded 4ms
approve ready
approve running
approve waiting for human approval
approve human decision: approved
approve succeeded 0ms
apply ready
apply running
[apply stdout] applied
apply succeeded 1ms
Run succeeded
```

`--store-dir` keeps the run. List the stored runs and replay one:

```bash
./bin/tarmind runs list
./bin/tarmind runs show RUN_ID
```

To start a graph of your own, copy this file, then check it without running it with
`tarmind graph validate PATH`. The format is described in [docs/graph-spec.md](docs/graph-spec.md).

## Desktop app

The app starts the engine on your machine and shows runs, approvals and a graph editor.

```bash
make build
cd desktop && npm ci
npm start
```

Details: [desktop/README.md](desktop/README.md).

## Agents

An agent step names one adapter, and you give the path of its program with `--adapter ID --ID-bin
/absolute/path`. The program gets only the environment variables that the step's `environment_refs` names.
Repeat `--redact-env NAME` for each of them that is set, otherwise `run` stops with a usage error.

Tarmind does not install or bundle any of these programs. You use your own account with the provider, and
you are responsible for it and for following the provider's terms.

| Agent | `--adapter` | Sign-in | Verified with the real CLI |
| --- | --- | --- | --- |
| Codex | `codex` | the CLI's own sign-in | Yes ([smoke](docs/validation/F1.2-codex-smoke.md), [demo](docs/validation/F1.7-real-codex-demo.md)) |
| Claude Code | `claude` | `ANTHROPIC_API_KEY` or `CLAUDE_CODE_OAUTH_TOKEN` | Partly: [one manual macOS run](docs/validation/F2.14-desktop-agents.md) with an API key, version not recorded; the full smoke was not run |
| Cursor CLI | `cursor-agent` | `CURSOR_API_KEY` | No |
| Gemini CLI | `gemini` | `GEMINI_API_KEY` | No |
| Grok Build | `grok` | `XAI_API_KEY` | No |
| GitHub Copilot CLI | `copilot` | `COPILOT_GITHUB_TOKEN` or `GH_TOKEN` | No |
| OpenCode | `opencode` | the key of the provider in `--opencode-model` | No |

"No" means the adapter is tested only against a stand-in program; this holds for Cursor CLI, Gemini CLI,
Grok Build, GitHub Copilot CLI and OpenCode. Codex was verified with versions 0.163.0-alpha.10.2 and
0.169.0. How to run Codex is described in
[docs/cli.md](docs/cli.md#installed-codex-adapter-f12).

## Install / run from a .dmg (macOS arm64)

The desktop app can be packaged as an unsigned `.dmg` for Apple silicon Macs,
so it starts from the Finder, Launchpad or the Dock instead of a terminal. There is no published download yet: build it yourself on
an Apple silicon Mac with Go, Node.js 24 and the repository checked out:

```bash
make desktop-package
open desktop/release/Tarmind-0.0.0-arm64.dmg   # the name carries desktop/package.json's version
```

Drag `Tarmind.app` to Applications and start it from there. The app runs
only the engine inside its own bundle (`Contents/Resources/bin/tarmind`,
built by the same command and stamped with the app's version); `TARMIND_BIN`
is ignored by a packaged app, and an engine of another version is refused
with an error naming both versions. Runs and settings live in the same
user-data directory as `npm start` (`~/Library/Application Support/tarmind-desktop`).

The app is not signed with a Developer ID and not notarized (ad-hoc signature
only). A `.dmg` you built on the same Mac opens without a warning. A copy
that was downloaded or sent from another computer is quarantined, and macOS
blocks its first start once. Approve it once, either:

- right-click (Control-click) `Tarmind.app` in Finder, choose **Open**, then
  **Open** again (macOS 14 and earlier), or
- start it once, then open **System Settings → Privacy & Security** and choose
  **Open Anyway** next to the Tarmind message (macOS 15 and later), or
- remove the quarantine attribute from that one app in a terminal:
  `xattr -dr com.apple.quarantine /Applications/Tarmind.app`.

Do not turn off Gatekeeper globally. Provider keys exported in `~/.zshrc`
or `~/.zprofile` reach a configured agent when the app is started from the
Finder or the Dock: the app asks the login shell, once per app run, for the
agent environment names its own environment lacks.
`launchctl setenv` or a terminal start stay as overrides, since the app's own
environment wins; Settings → Agents shows why a name reads not set. Limits: macOS arm64 only, no release workflow
or downloads, no auto-update (the app makes no update request).

## Command reference

```text
tarmind graph validate PATH [--json]
tarmind graph permissions PATH [--json]
tarmind graph import --from agentctl-v1 SOURCE [--output FILE] [--workdir DIR] [--allow-weaker] [--json]
tarmind run PATH [--input key=value]... [--redact-env NAME]... [--approve NODE]... [--reject NODE]... [--store-dir DIR] [--record-values] [--record-diffs] [--keep-shell-logs] [--resumable] [--policy-mode audit|enforce] [--run-timeout D] [--cancel-grace D] [--max-concurrency N] [--worktree-root ABSOLUTE_PATH] [--retain-worktrees never|failed|always] [--adapter ID]... [--<id>-bin ABSOLUTE_PATH]... [--opencode-model PROVIDER/MODEL] [--watch | --json]
tarmind serve [--store-dir DIR] [--redact-env NAME]... [--record-values] [--record-diffs] [--keep-shell-logs] [--resumable] [--policy-mode audit|enforce] [--cancel-grace D] [--max-concurrency N] [--worktree-root ABSOLUTE_PATH] [--retain-worktrees never|failed|always] [--<id>-bin ABSOLUTE_PATH]... [--opencode-model PROVIDER/MODEL]
tarmind adapters [--json]
tarmind runs list [--store-dir DIR] [--json]
tarmind runs show RUN_ID [--store-dir DIR] [--json]
tarmind runs resume RUN_ID [--store-dir DIR] [--approve NODE]... [--reject NODE]... [--retry NODE]... [--adapter ID]... [--<id>-bin ABSOLUTE_PATH]... [--opencode-model PROVIDER/MODEL] [--json | --watch]
tarmind runs orphans [RUN_ID] [--store-dir DIR] [--json]
tarmind runs orphans RUN_ID --terminate [--cancel-grace D] [--store-dir DIR] [--json]
tarmind runs prune [--store-dir DIR] [--dry-run] [--json]
tarmind runs export RUN_ID --format json|csv [--output FILE] [--store-dir DIR]
tarmind diagnostics [--output FILE] [--store-dir DIR] [--json]
tarmind self-check
tarmind version
```

`tarmind help [COMMAND]`, or `--help` after a command, prints its flags. Behaviour, exit codes, recording,
secrets and resume are described in [docs/cli.md](docs/cli.md).

## Security

Tarmind runs commands and agents with your user rights. **It is not a sandbox.** `isolation: worktree`
gives a step its own directory, not a permission boundary. The execution policy only records by default,
and it never confines a process. Redaction covers only the values you configure. Agents send what they
work on to their providers. See [docs/security-model.md](docs/security-model.md) for the limits, and
[SECURITY.md](SECURITY.md) to report a vulnerability privately.

## License

Tarmind is source-available under the
[PolyForm Noncommercial License 1.0.0](LICENSE); see also [NOTICE](NOTICE). Commercial use needs a
separate license: hello@neuvelia.com. Third-party software is listed in
[THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES).

## Help

- A problem or an idea: open a [GitHub issue](https://github.com/Neuvelia/agent-plane/issues). Include the
  output of `tarmind version` and your operating system.
- A vulnerability: follow [SECURITY.md](SECURITY.md), not a public issue.
- Anything else: hello@neuvelia.com.

Common problems:

- `E_HUMAN_NO_PROVIDER`: the graph has a human step and there is no terminal to ask. Pass
  `--approve NODE` or `--reject NODE`, or run it in a terminal.
- `go.mod requires go >= 1.26.12` from a step of `hello-parallel.yaml` or `phase0-cli.yaml`: these examples
  run `go` with `GOTOOLCHAIN=local`, so your installed Go must be at least that version.

What exists and what is planned: [docs/roadmap.md](docs/roadmap.md).

Working on Tarmind itself: [CONTRIBUTING.md](CONTRIBUTING.md). Changes: [CHANGELOG.md](CHANGELOG.md).
