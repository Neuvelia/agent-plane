# ADR-0080 - The desktop reads missing agent environment names from the login shell

**Status:** accepted (owner, 2026-12-22, #385 decisions 1 = A, 2 = A, 3 = A); decisions 4 to 9 are the
implementation details the owner left open, proposed in the implementing PR
**Date:** 2026-12-22
**Amends:** ADR-0062 decision 1 (source of provider keys) and decision 7 (remedies); adopts ADR-0062 Alternative A
**Related:** ADR-0058 (set `environment_refs` must be redacted), ADR-0060 (sidecar adapters), ADR-0029 (redaction is
raw-value and best effort), ADR-0028 (process-tree ownership), `docs/features/F2.14a-agent-keys-from-login-shell.md`,
`docs/validation/F2.14-desktop-agents.md`

> Since ADR-0090 the app is English only: read "PL" or "both languages" below as historical.

## Context

ADR-0062 decision 1 makes Electron main's own process environment the only source of provider keys. An app started
from the macOS Finder, Dock or Spotlight is started by `launchd` and does not see variables exported in shell startup
files (`~/.zshrc`, `~/.zprofile`). The remedies of ADR-0062 decision 7 (`launchctl setenv` after every login, or a
terminal start) were checked on a Mac on 2026-12-21 (`docs/validation/F2.14-desktop-agents.md`): they work, but they
are tiring in daily use, and a packaged app (REL1) is started by `launchd` too.

On #385 the owner chose:

1. **A**: main reads the login shell's environment once at start (`$SHELL -l -i -c ...` with a timeout), taking only
   the names the sidecar needs (ADR-0062 Alternative A, rejected for v1, now adopted).
2. **A**: the app's own process environment wins; the login shell is used only for names not set there.
3. **A**: on failure (no `$SHELL`, non-zero exit, timeout, unparsable output) the app starts as today; the affected
   names read "not set" and Settings shows why, with the ADR-0062 remedies.

ADR-0062 Alternative A was rejected for v1 because startup files can prompt, hang or print to stdout, because the
app's trust layer then executes user scripts, and because `env` reads every variable to keep a few. Decisions 4 to 9
below answer those objections.

## Decision

1. **Source (owner decision 1 = A).** For the agent environment names of the configured adapters (ADR-0062 decision 4:
   provider names plus extra names of every adapter passed to `serve`), Electron main asks the person's login shell
   for each name that main's own environment does not set. No other name is asked for. ADR-0062 decision 1 still
   holds for everything else: the sidecar's environment is main's, the login shell adds only these names.
2. **Precedence (owner decision 2 = A).** A name set in main's environment (a terminal start, `launchctl setenv`)
   keeps main's value and is never asked of the shell. The login shell's value is used only for a name main lacks.
3. **Failure (owner decision 3 = A).** When the shell cannot be read, the sidecar starts exactly as before this ADR.
   Each name asked for in that read reads "not set" and carries one reason code, shown in Settings, Agents and the
   New run summary next to the name, with the remedies:

   | Code | When |
   | --- | --- |
   | `no_shell` | `SHELL` is not set in main's environment or is not an absolute path |
   | `unsupported_shell` | the base name of `SHELL` is not one of decision 6's shells |
   | `timed_out` | no complete answer within 5 s; the shell's process group is killed |
   | `exit_failed` | the shell could not start, or exited non-zero or by a signal |
   | `unreadable` | it exited 0 but its output had no complete marked answer, or exceeded 256 KiB |

   The app never refuses to start because of the login shell.
4. **When.** Main reads the shell before a sidecar start, after the adapter table and `agents.json` are read, only
   when a configured adapter has an agent environment name that main's environment lacks and that was not asked
   of the shell earlier in this app run. With the agents already configured, that is once, at the first start.
   A later start asks again only for names that appear later (an adapter configured or an extra name added in
   Settings); it never asks again for a name already asked, whether that read succeeded or failed. A value exported
   later, or a fixed startup file, applies after an app restart, as ADR-0062 decision 8 already says. When main's
   environment sets every needed name (a terminal start with the keys exported), no shell starts.
5. **How the shell runs.** `spawn(SHELL, ['-l', '-i', '-c', SCRIPT, 'agentplane-env', MARKER, NAME...])`: argv
   only, no string built from user data; the names already match `^[A-Za-z_][A-Za-z0-9_]{0,127}$` (ADR-0062
   decision 3); `MARKER` is 128 random bits from `crypto.randomBytes`. `-l` and `-i` make zsh read `~/.zprofile` and
   `~/.zshrc` and bash its login files, where people export keys. stdin is `/dev/null`, stderr is discarded, the
   child is `detached` (its own session and process group, no controlling terminal, so it cannot prompt), its
   environment is main's own. A hard 5 s timeout sends `SIGKILL` to the whole process group. A startup file that
   reads stdin gets end of file. The fixed `SCRIPT` prints, for each name that `printenv` reports set, `NAME\0VALUE\n\0`
   between two `MARKER\0` tokens, through `command printf` and `command printenv`, so aliases and functions defined by
   startup files are not used. Main parses only the text between the first two marker tokens; text a startup file
   prints before or after them is ignored. A name that was not asked for, a missing token or a malformed body makes
   the whole answer `unreadable`. Processes a startup file leaves running after a successful answer are not killed
   (an `ssh-agent`, for example); only a timed out or oversized read kills the group.
6. **Shells and platforms.** Main reads the shell on macOS and Linux, for the shells whose `-l -i -c` and builtins
   the script relies on: `sh`, `bash`, `zsh`, `dash`, `ksh` and `mksh`. Other shells (`fish`, `nu`, `tcsh`) get
   `unsupported_shell`; their users keep ADR-0062's remedies. Linux gets the same behaviour as macOS: a desktop
   launcher there also misses `~/.bashrc`, and the read has the same bounds. Windows is not read (no login shell;
   Windows execution is F3.4a) and shows no reason.
7. **Values stay in main and the sidecar.** Main keeps the values read for the asked names in memory for the app's
   lifetime and discards everything else the shell printed when the read ends; the shell prints no other name.
   Values go only into the sidecar's environment. They are never logged, written to `agents.json` or any file, put
   in argv, events, the store or the bridge. The renderer still receives `{name, set}` per agent environment name,
   plus `reason` (decision 3's code) for a name that is not set after a failed read; never a value.
8. **Same rules as main's own values.** A value from the shell is added to the sidecar's environment only for an
   agent environment name of an adapter that this start configures, after the provider-catalogue names were
   removed (ADR-0062 decision 5). So a shell value for an adapter that `serve` refused (the exit-2 fallback) or that
   is not configured never reaches the sidecar. Every set agent environment name, from either source, is passed
   once as `--redact-env` (ADR-0062 decision 6, ADR-0058).
9. **Remedies (amends ADR-0062 decision 7).** The UI now says that the app reads its own environment and, for
   configured agents, the login shell. The first remedy is to export the variable in the shell's startup file and
   restart the app. `launchctl setenv` (macOS) and a terminal start stay as overrides, since main's environment wins;
   on Linux the graphical session (`~/.config/environment.d`) stays a remedy too.

## Alternatives considered

### Alternative A: keychain or libsecret (#385 decision 1 = B)

Not chosen by the owner: the app would store secrets and need a UI to set, replace and remove them. It stays with F3.9.

### Alternative B: a LaunchAgent that runs `launchctl setenv` at login (#385 decision 1 = C)

Not chosen by the owner: it keeps the remedy and adds a file the person must maintain.

### Alternative C: dump the whole environment (`env`, `env -0`) and filter in main

Pros:

- Simpler script.

Cons:

- Every variable of the shell, including unrelated secrets, would cross into main; `env -0` is not in every `env`.
  Rejected: the script prints only the names asked for (decision 5).

### Alternative D: run the Electron binary as Node inside the shell (`ELECTRON_RUN_AS_NODE`) to print JSON

Pros:

- Exact JSON, used by some editors.

Cons:

- Depends on the `RunAsNode` fuse, which a packaged app (REL1) may turn off, and runs the app's own binary inside
  user scripts. Rejected for the POSIX builtins of decision 5.

### Alternative E: read the shell again at every sidecar start

Pros:

- A key exported later applies after a restart of the engine instead of the app.

Cons:

- A broken or slow startup file would cost up to 5 s at every restart, and the owner chose "once at start".
  Rejected (decision 4).

## Consequences

### Positive

- A key exported in `~/.zshrc` or `~/.zprofile` reaches a configured agent when the app is started from the Dock,
  without `launchctl` or a terminal.
- A shell value follows every ADR-0062 rule: stripped unless its adapter is configured, redacted when set, never shown.
- A failed read is visible by name with a reason; nothing else changes.

### Negative / trade-offs

- The app runs the person's startup files (once per app run, bounded to 5 s, no terminal, no stdin). A startup file
  with side effects (a message, a daemon) runs once more per app start.
- A startup file that never ends delays the first sidecar start by up to 5 s.
- Users of `fish` and other non-POSIX shells keep the ADR-0062 remedies.
- A grandchild that leaves the process group (its own `setsid`) survives a timed out read.

## Compatibility and migration

Graph schema, event schema, store, `agents.json` and the loopback API are unchanged. The bridge view of an agent
environment name gains an optional `reason`. A terminal start or `launchctl setenv` behaves as before (decision 2).

## Validation

- Electron main (vitest, a fake `zsh` that wraps `/bin/sh`): a name set only in the shell is delivered, redacted and
  reads set; main's value wins; no shell when every name is set; one read per name; unrelated variables and
  unconfigured adapters' keys are discarded; noise around the markers is ignored; `no_shell`, `unsupported_shell`,
  `exit_failed`, `unreadable` and `timed_out` (with the process group killed) read not set with the reason; no value
  in the view, argv or files main wrote (F2.14a-AC1 to AC6).
- Renderer: the reason in EN and PL in Settings and the New run summary, with the remedies (F2.14a-AC7).
- Real-Electron e2e with a fake `$SHELL` (F2.14a-AC8).
- Manual macOS check by the owner (F2.14a-AC9): Dock start with the key only in `~/.zshrc` reads set; with
  `launchctl setenv` too, the `launchctl` value wins; with a broken `~/.zshrc`, not set with the reason.
