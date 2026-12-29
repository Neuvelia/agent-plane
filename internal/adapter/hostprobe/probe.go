// Package hostprobe reports the platform facts that decide which permissions
// of a graph this machine could enforce (F3.9a T3, ADR-0029). It reads only
// kernel and Git availability, changes nothing and never installs anything. It
// is imported by the composition root alone: a package that learns what the
// kernel can confine must not be reachable from the engine.
package hostprobe

import (
	"context"
	goruntime "runtime"

	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/gitlocate"
)

// Host probes the machine the process runs on.
type Host struct{}

// Probe returns the facts of this machine. It never fails: a mechanism that
// cannot be confirmed is reported unavailable, never assumed.
func (Host) Probe(ctx context.Context) (permissions.Facts, error) {
	if err := ctx.Err(); err != nil {
		return permissions.Facts{}, err
	}
	facts := kernelFacts()
	facts.GitEvidence = gitEvidence()
	return facts, nil
}

// gitEvidence is POSIX-only: Git-observed evidence does not run on Windows yet.
func gitEvidence() bool {
	if goruntime.GOOS == "windows" {
		return false
	}
	_, err := gitlocate.ResolveGit()
	return err == nil
}
