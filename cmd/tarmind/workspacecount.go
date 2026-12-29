package main

import (
	"context"
	"errors"

	"github.com/Neuvelia/tarmind/internal/api"
	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// countWorkspace adapts gitstate.CountWorkingTree to the API seam (ADR-0073).
// It maps every failure to a closed reason code; no error text or path leaves.
func countWorkspace(ctx context.Context, workspace string) (api.WorkspaceCount, string) {
	count, err := gitstate.CountWorkingTree(ctx, workspace)
	if err == nil {
		return api.WorkspaceCount{Modified: count.Modified, Untracked: count.Untracked}, ""
	}
	var ce *gitstate.CountError
	if !errors.As(err, &ce) {
		return api.WorkspaceCount{}, api.WorkspaceGitFailed
	}
	reasons := map[gitstate.CountReason]string{
		gitstate.CountInvalid:        api.WorkspaceInvalid,
		gitstate.CountMissing:        api.WorkspaceMissing,
		gitstate.CountNotRepository:  api.WorkspaceNotRepository,
		gitstate.CountGitUnavailable: api.WorkspaceGitUnavailable,
		gitstate.CountTimeout:        api.WorkspaceTimeout,
		gitstate.CountFilterDriver:   api.WorkspaceFilterDriver,
		gitstate.CountTooLarge:       api.WorkspaceTooLarge,
	}
	if reason, ok := reasons[ce.Reason]; ok {
		return api.WorkspaceCount{}, reason
	}
	return api.WorkspaceCount{}, api.WorkspaceGitFailed
}
