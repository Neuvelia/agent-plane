package main

import (
	"context"

	"github.com/Neuvelia/tarmind/internal/api"
	"github.com/Neuvelia/tarmind/internal/app/permissions"
)

// gitCheckLimit is how many Git checks of requests run at a time in one server,
// all requests and routes together (ADR-0073, amendment of 2026-12-29).
const gitCheckLimit = 4

// gitChecks is that shared limit: the workspace counts and work tree questions
// of requests take a slot. Git work of runs does not pass through it.
type gitChecks chan struct{}

func newGitChecks() gitChecks { return make(gitChecks, gitCheckLimit) }

// enter waits for a slot for as long as ctx lasts. When it reports true, the
// caller calls leave after its check.
func (c gitChecks) enter(ctx context.Context) bool {
	select {
	case c <- struct{}{}:
	case <-ctx.Done():
		return false
	}
	if ctx.Err() != nil {
		c.leave()
		return false
	}
	return true
}

func (c gitChecks) leave() { <-c }

// limitCount makes count take its turn. A count that never got one ran out of
// time.
func (c gitChecks) limitCount(count api.WorkspaceCountFunc) api.WorkspaceCountFunc {
	return func(ctx context.Context, workspace string) (api.WorkspaceCount, string) {
		if !c.enter(ctx) {
			return api.WorkspaceCount{}, api.WorkspaceTimeout
		}
		defer c.leave()
		return count(ctx, workspace)
	}
}

// limitedWorkTrees asks prober in turn. A question that never got a slot is
// unanswered, like one the time budget did not reach.
type limitedWorkTrees struct {
	checks gitChecks
	prober permissions.WorkTreeProber
}

// WorkTreeRoot implements permissions.WorkTreeProber.
func (l limitedWorkTrees) WorkTreeRoot(ctx context.Context, dir string) bool {
	if !l.checks.enter(ctx) {
		return false
	}
	defer l.checks.leave()
	return l.prober.WorkTreeRoot(ctx, dir)
}

// ownedWorkTrees asks prober for the preflight of a served run: a stopping
// server ends its Git within the bound of requests and waits for it (F3.4).
type ownedWorkTrees struct {
	server *api.Server
	prober permissions.WorkTreeProber
}

// WorkTreeRoot implements permissions.WorkTreeProber.
func (o ownedWorkTrees) WorkTreeRoot(ctx context.Context, dir string) bool {
	owned, done, ok := o.server.OwnWork(ctx)
	if !ok {
		return false
	}
	defer done()
	return o.prober.WorkTreeRoot(owned, dir)
}
