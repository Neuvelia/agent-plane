package claudecode

import (
	"context"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

// runProcess runs the Claude Code CLI through cliproc, which owns the tree
// through proctree, discards stderr and maps classified failures to claude_*
// diagnostics through fail.
func runProcess(ctx context.Context, spec cliproc.Spec) error {
	return cliproc.RunDiagnosed(ctx, spec, "Claude Code", fail)
}
