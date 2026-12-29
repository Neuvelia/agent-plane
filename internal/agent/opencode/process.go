package opencode

import (
	"context"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

// runProcess runs the OpenCode CLI through cliproc, which owns the tree through
// proctree, discards stderr and maps classified failures to opencode_*
// diagnostics through fail.
func runProcess(ctx context.Context, spec cliproc.Spec) error {
	return cliproc.RunDiagnosed(ctx, spec, "OpenCode", fail)
}
