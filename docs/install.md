# Install Tarmind

This page is for the first release, `v0.1.0-alpha.1`, and was written before it. **If the
[releases page](https://github.com/Neuvelia/agent-plane/releases) does not show that release, nothing is
published yet**: there is nothing to download, and the only way to use Tarmind is to
[build it from source](../README.md#install). A file that this page names and the release does not hold is
not published.

The first release is a pre-release for testing. Commands, files and formats can still change. Its files are
not signed with an Apple Developer ID and not notarized. Tarmind runs on Linux and macOS, on amd64 (Intel
and AMD) and arm64 processors. Windows is not supported. Tarmind is source-available under the
[PolyForm Noncommercial License 1.0.0](../LICENSE).

**Tarmind is not a sandbox.** Commands and agents that it starts run with your user rights. Treat a graph
file from someone else like a script from someone else: read it before you run it.

## Which file do I need?

There are two things to install. You can have both.

- The **desktop app**: a window in which you build graphs, run them and approve steps.
- The **command line tool** `tarmind`, for a terminal. The desktop app does not need it.

Find out what your computer is:

- **Linux:** open a terminal and run `uname -m`. `x86_64` means **amd64**; `aarch64` means **arm64**.
- **macOS:** open the Apple menu and choose **About This Mac**. A line with "Chip: Apple" means Apple
  silicon (**arm64**). A line with "Processor" and "Intel" means Intel (**amd64**).

| Your computer | Command line tool | Desktop app |
| --- | --- | --- |
| Linux, amd64 | `tarmind-0.1.0-alpha.1-linux-amd64.tar.gz` | `tarmind-desktop-0.1.0-alpha.1-linux-amd64.deb` (Debian, Ubuntu) |
| Linux, arm64 | `tarmind-0.1.0-alpha.1-linux-arm64.tar.gz` | `tarmind-desktop-0.1.0-alpha.1-linux-arm64.deb` (Debian, Ubuntu) |
| macOS, Apple silicon | `tarmind-0.1.0-alpha.1-darwin-arm64.tar.gz` | `Tarmind-0.1.0-alpha.1-arm64.dmg` (planned) |
| macOS, Intel | `tarmind-0.1.0-alpha.1-darwin-amd64.tar.gz` | `Tarmind-0.1.0-alpha.1-x64.dmg` (planned) |

`darwin` in a file name means macOS.

- The first alpha has the Linux desktop app as a `.deb` only, for Debian, Ubuntu and systems that install
  such packages. It has no AppImage.
- The macOS desktop packages are planned for release. Choose `x64` for Intel and `arm64` for Apple silicon.

## Download

On the [releases page](https://github.com/Neuvelia/agent-plane/releases), open `v0.1.0-alpha.1` and download
your file and `SHA256SUMS` into the same folder.

Or use a terminal. This example is for the command line tool on Linux, amd64; put your own file name from
the table in the first and second command:

```bash
curl -fLO https://github.com/Neuvelia/agent-plane/releases/download/v0.1.0-alpha.1/tarmind-0.1.0-alpha.1-linux-amd64.tar.gz
curl -fLO https://github.com/Neuvelia/agent-plane/releases/download/v0.1.0-alpha.1/SHA256SUMS
```

## Check the download

`SHA256SUMS` lists a fingerprint of every file. The check shows that your copy is the file that was
released. In a terminal, go to the folder with the two files (for example `cd ~/Downloads`) and run:

```bash
sha256sum --ignore-missing -c SHA256SUMS        # Linux
shasum -a 256 --ignore-missing -c SHA256SUMS    # macOS
```

A good file gives one line for each downloaded file, ending in `OK`:

```text
tarmind-0.1.0-alpha.1-linux-amd64.tar.gz: OK
```

If it does not:

- `FAILED`: the file is not the released one. Do not open, unpack or install it. Delete it, download it and
  `SHA256SUMS` again from the releases page, and check again. If it fails again, do not use it, and report
  it (see [Problems and security reports](#problems-and-security-reports)).
- `no file was verified` and no `FAILED` line: no file in the folder has a name from the list. Your browser may have renamed the
  file (for example to `... (1).tar.gz`) or unpacked it. Download it again, or with `curl` as above.

### Optional: check who built it

The checksum comes from the same page as the file. With the [GitHub CLI](https://cli.github.com/) installed
and signed in (`gh auth login`), you can also check that the release workflow of this repository built the
file. Replace the file name with yours:

```bash
gh attestation verify tarmind-0.1.0-alpha.1-linux-amd64.tar.gz --repo Neuvelia/agent-plane --signer-workflow Neuvelia/agent-plane/.github/workflows/release.yml
```

If this fails, do not use the file.

## Command line tool

### Unpack and install

Run these in the folder with the download. They install `tarmind` for your user only and need no
administrator rights. For another computer, change `linux-amd64` in the first two lines:

```bash
tar -xzf tarmind-0.1.0-alpha.1-linux-amd64.tar.gz
cd tarmind-0.1.0-alpha.1-linux-amd64
mkdir -p ~/.local/bin
cp tarmind ~/.local/bin/
```

Tell your terminal to look there. On Linux with `bash`:

```bash
echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.bashrc
```

On macOS with `zsh`:

```bash
echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zshrc
```

Then close the terminal and open a new one.

### macOS: approve the unsigned file

macOS blocks a copy that was downloaded with a browser, because the file is not signed. After the checksum
check, remove the download mark from this one file:

```bash
xattr -d com.apple.quarantine ~/.local/bin/tarmind
```

`No such xattr` means the file has no mark and there is nothing to do. Do not turn off Gatekeeper.

### Check that it works

```bash
tarmind version
tarmind self-check
```

The first line of `tarmind version` is `0.1.0-alpha.1`. `self-check` runs a small built-in graph and prints a line that starts
with `self-check passed`.

### Your first run, without an agent

The archive holds no example graph, so make one. This needs no agent, no account and no Git. The commands
only print text. Copy the whole block into the terminal:

```bash
mkdir -p ~/tarmind-first
cd ~/tarmind-first
cat > first.yaml <<'EOF'
schema_version: 0
id: first
inputs: {}
nodes:
  left:
    type: shell
    config: {command: /usr/bin/printf, args: ["left"]}
    outputs:
      stdout: {type: string, required: true}
  right:
    type: shell
    config: {command: /usr/bin/printf, args: ["right"]}
    outputs:
      stdout: {type: string, required: true}
  approve:
    type: human
    config: {prompt: "Join the two texts?", context_inputs: [left_text]}
    inputs:
      left_text: {type: string, required: true}
    outputs:
      decision: {type: string, required: true}
  join:
    type: shell
    inputs:
      left_text: {type: string, required: true}
      right_text: {type: string, required: true}
      decision: {type: string, required: true}
    config:
      command: /bin/sh
      args: ["-c", 'printf "joined: %s and %s\n" "$LEFT_TEXT" "$RIGHT_TEXT"']
      input_env: {left_text: LEFT_TEXT, right_text: RIGHT_TEXT}
    outputs:
      stdout: {type: string, required: true}
edges:
  - {from: left.outputs.stdout, to: approve.inputs.left_text}
  - {from: left.outputs.stdout, to: join.inputs.left_text}
  - {from: right.outputs.stdout, to: join.inputs.right_text}
  - {from: approve.outputs.decision, to: join.inputs.decision}
outputs:
  result: {from: join.outputs.stdout}
EOF
tarmind run first.yaml --watch --store-dir .tarmind/runs
```

The two first steps run at the same time. Then Tarmind asks `Approve? [y/n]`. Type `y` and press Enter. The
last step prints `joined: left and right`, and the output ends with `Run succeeded`. `--store-dir` keeps the
record of the run; `tarmind runs list` in the same folder shows it.

Where to go next: `tarmind help`, the [command reference](cli.md) and the [graph format](graph-spec.md).
Steps that work on a repository need [Git](https://git-scm.com/) (2.38 or newer for `isolation: worktree`).
Agent steps need the agent's own command line tool and your own account with its provider. Neither is
included.

## Desktop app

The app brings its own copy of the engine. Git is not part of it: install it if you want to work with agents
and repositories (on Debian and Ubuntu `apt` installs it with the app; on macOS run `xcode-select --install`).

### Linux (.deb)

In the folder with the download, after the checksum check:

```bash
sudo apt install ./tarmind-desktop-0.1.0-alpha.1-linux-amd64.deb
```

Keep the `./` in front of the name. Start **Tarmind** from your applications menu, or run `tarmind-desktop`
in a terminal.

Installing and removing the package runs its own scripts as root: they add or remove the `tarmind-desktop`
command and, on systems with AppArmor, a profile that lets the app create its sandbox, and installing also
sets the rights of Chromium's sandbox helper and refreshes the menu databases.

The app needs that sandbox. If it does not start, report it; do not turn the sandbox or a protection of your
system off.

To **update**, download and check the newer `.deb` and install it with the same `sudo apt install` command.
The app does not update itself. To **remove** it:

```bash
sudo apt remove tarmind-desktop
```

### macOS (.dmg, Apple silicon and Intel)

Only if the release holds a `.dmg`. Check the file, open it and drag **Tarmind** to Applications. The app is
not signed with a Developer ID, so macOS blocks a downloaded copy the first time. Approve it once, in one of
these ways:

- macOS 15 and later: start it once, then open **System Settings → Privacy & Security** and choose
  **Open Anyway** next to the Tarmind message.
- macOS 14 and earlier: Control-click `Tarmind.app` in Finder, choose **Open**, then **Open** again.
- Or in a terminal: `xattr -dr com.apple.quarantine /Applications/Tarmind.app`

Do not turn off Gatekeeper. To update, replace the app in Applications. To remove it, move it to the Trash.

### First graph

1. At the first start the app shows a short setup. You can leave your name empty. Press **Next**.
2. Connecting an agent can wait. Press **Next**.
3. Choose **Wait for my approval**, press **Create graph** and choose where to save the file.
4. Press **Save and run**, then **Start run**. When the run stops at the approval step, press **Approve**.

These commands only print text. You can also press **Skip setup** and later choose **New graph…** in the
Editor.

## Where your data is

Removing Tarmind does not remove your data. Delete these folders yourself if you no longer want it.

| What | Linux | macOS |
| --- | --- | --- |
| Desktop app: runs and settings | `~/.config/tarmind-desktop` | `~/Library/Application Support/tarmind-desktop` |
| Work folders of steps with `isolation: worktree` | `~/.cache/tarmind/worktrees` | `~/Library/Caches/tarmind/worktrees` |

- On Linux, `XDG_CONFIG_HOME` and `XDG_CACHE_HOME` move the two folders if you have set them.
- The command line tool keeps the record of a run only where `--store-dir` says, such as `.tarmind/runs` in
  the folder you ran it in.
- Graph files stay where you saved them. Steps with `isolation: worktree` also leave Git refs under
  `refs/tarmind/` in the repository.
- A stored run can contain sensitive text. See [the security model](security-model.md).

To remove the command line tool, delete `~/.local/bin/tarmind` and the folder you unpacked.

## What has not been tried

- This page was written before the first release: its download links and the attestation check have not been
  tried on published files.
- The Linux amd64 command line archive was built and tried locally. The arm64 and macOS archives were built
  but not run.
- The `.deb` has not been installed on a real system: its install and removal scripts have not run.
- The desktop app for Linux arm64 has never been started.
- The `.deb` has not been tried on an Ubuntu 24.04 that restricts the sandbox, which its AppArmor profile is
  for.
- A downloaded, quarantined copy has not been tried on macOS.

## Problems and security reports

A problem or an idea: open a [GitHub issue](https://github.com/Neuvelia/agent-plane/issues). Say your
operating system, your processor and the output of `tarmind version` (or the version the app shows).
`tarmind diagnostics --output report.txt` writes a report you can attach; read it first.

A security problem: **do not open a public issue.** Follow [SECURITY.md](../SECURITY.md), or write to
hello@neuvelia.com.
