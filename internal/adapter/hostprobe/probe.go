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
type Host struct {
	// NetworkIsolation tries what a launch without network does and says why it
	// cannot. The composition root gives the mechanism's own check, because
	// adapters never import each other; nil means unavailable.
	NetworkIsolation func(context.Context) error
}

// WithoutNetwork is h with the network left untried, for a graph that does not
// ask for network: off.
func (h Host) WithoutNetwork() permissions.Prober {
	h.NetworkIsolation = nil
	return h
}

// Probe returns the facts of this machine. It never fails: a mechanism that
// cannot be confirmed is reported unavailable, never assumed.
func (h Host) Probe(ctx context.Context) (permissions.Facts, error) {
	if err := ctx.Err(); err != nil {
		return permissions.Facts{}, err
	}
	facts := kernelFacts()
	facts.UserNamespaces = h.NetworkIsolation != nil && h.NetworkIsolation(ctx) == nil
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
