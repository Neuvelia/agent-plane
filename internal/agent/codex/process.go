package codex

import (
	"context"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

// runProcess runs the Codex CLI through cliproc, which owns the tree through
// proctree, discards stderr and maps classified failures to codex_*
// diagnostics through fail.
func runProcess(ctx context.Context, spec cliproc.Spec) error {
	return cliproc.RunDiagnosed(ctx, spec, "Codex", fail)
}
