package run

// GoldenNodeRunSuffix follows the node run ID in the directory name of the
// temporary worktree of a golden proof (F1.4c), so that it differs from that of
// the node run's own isolated worktree. `runs worktrees` (ADR-0095) recognises
// a leftover by it.
const GoldenNodeRunSuffix = "-golden"
