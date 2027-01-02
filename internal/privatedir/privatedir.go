// Package privatedir creates directories that only the current user can use:
// the worktree root (ADR-0082) and the run store (ADR-0029, "secrets on
// Windows", S7). On Linux and macOS that is mode 0700, on Windows an access list.
package privatedir

// mode is the Unix mode of every directory this package creates.
const mode = 0o700
