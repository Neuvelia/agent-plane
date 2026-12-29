package grok

import (
	"context"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

// runProcess runs the Grok Build CLI through cliproc, which owns the tree
// through proctree, discards stderr and maps classified failures to grok_*
// diagnostics through fail.
func runProcess(ctx context.Context, spec cliproc.Spec) error {
	return cliproc.RunDiagnosed(ctx, spec, "Grok Build", fail)
}
