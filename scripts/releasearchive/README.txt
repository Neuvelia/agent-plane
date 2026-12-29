Tarmind {{version}} for {{target}}
Built from commit {{commit}}.

Tarmind is a local-first execution and control plane for AI coding agents. It is
source-available under the PolyForm Noncommercial License 1.0.0 (LICENSE,
NOTICE); it is not open source. Licenses of other software built into the
program are in THIRD_PARTY_NOTICES.

First run, from this directory:

  ./tarmind version
  ./tarmind self-check
  ./tarmind help

You need Git. An Agent step also needs the provider's own command line tool,
which you install and sign in to yourself.

This build is not signed. On macOS, after you have checked the download against
SHA256SUMS, remove the quarantine mark from this program only:

  xattr -d com.apple.quarantine ./tarmind

If the program has no such mark, the command says so; that is harmless. Do not
turn Gatekeeper off.

Limits:
- Linux and macOS only.
- Steps share one workspace unless a loop Agent or loop Shell step opts in to
  "isolation: worktree". That isolation is not a sandbox.
- An interrupted run can be resumed only if it was started with --resumable.

Documentation: https://github.com/Neuvelia/agent-plane
