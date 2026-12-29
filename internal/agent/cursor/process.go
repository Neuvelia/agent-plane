package cursor

import (
	"context"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

// runProcess runs the Cursor CLI (cliproc appends "CLI" to its messages)
// through cliproc, which owns the tree through proctree, discards stderr and
// maps classified failures to cursor_* diagnostics through fail.
func runProcess(ctx context.Context, spec cliproc.Spec) error {
	return cliproc.RunDiagnosed(ctx, spec, "Cursor", fail)
}
