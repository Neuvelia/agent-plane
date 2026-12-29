package copilot

import (
	"context"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

// runProcess runs the Copilot CLI through cliproc, which owns the tree through
// proctree, discards stderr and maps classified failures to copilot_*
// diagnostics through fail.
func runProcess(ctx context.Context, spec cliproc.Spec) error {
	return cliproc.RunDiagnosed(ctx, spec, "Copilot", fail)
}
