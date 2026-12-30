# Security policy

## Report a vulnerability

Please do not open a public issue. Report privately:

- Email: hello@neuvelia.com.
- GitHub private vulnerability reporting, when the repository's
  [Security tab](https://github.com/Neuvelia/agent-plane/security) offers **Report a vulnerability**.

Say which commit you used, your operating system, what you did and what happened. Do not send real
secrets.

## Supported versions

There is no release yet. Reports are checked against the `main` branch.

## What Tarmind protects, and what it does not

Tarmind runs commands and agents on your machine with your user rights. Treat a graph file from someone
else like a script from someone else: read it before you run it.

- **It is not a sandbox.** `isolation: worktree` gives a step its own directory; it is not a permission
  boundary.
- **The execution policy** covers only what a graph declares in `policy`, and the secrets it declares. The
  default mode, `audit`, blocks nothing: it only records. The `enforce` mode, set with `--policy-mode
  enforce` or in the graph, refuses some launches and changes, and refuses to start a run whose policy it
  cannot enforce. On Linux, `enforce` limits where a Shell command and its test check write, and takes
  their network, when the graph asks for it; no other process is confined by a policy.
- **Secrets and redaction.** A graph holds references, not secret values. Redaction covers only the
  values you configure and is best effort. A process that is given a secret can read and send it.
- **Stored data.** A run store is readable by every process that runs as you. Recorded values, diffs and
  logs can contain sensitive data, and a `--resumable` run stores its values unredacted.
- **Network.** The local API of `tarmind serve` listens on loopback and needs a token. Agents send what
  they work on to their providers.

The full list of limits is in [docs/security-model.md](docs/security-model.md).
