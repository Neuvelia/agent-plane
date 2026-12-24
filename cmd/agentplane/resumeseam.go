package main

import (
	"context"

	"agentplane/internal/domain/resume"
)

// SEAM for the parallel F3.3-Q14/Q15 work in internal/domain/resume and
// internal/gitstate; both functions of this file get their bodies when it is
// merged:
//   - completeResumeFacts: ask resume.RetryLeftovers(loaded.log,
//     loaded.graph.def, selection.Retry), observe each with Git into
//     facts.Leftovers, and set facts.Redacted when
//     loaded.launch.manifest.RedactEnv is not empty;
//   - refusalPaths: map Refusal.Paths of E_RESUME_SCOPE_VIOLATION.

// completeResumeFacts adds the facts the planner does not take yet.
func completeResumeFacts(_ context.Context, _ loadedResume, _ resume.Selection, _ *resume.Facts) error {
	return nil
}

// refusalPaths lists the workspace paths a refusal names.
func refusalPaths(_ *resume.Refusal) []cliPath { return nil }
