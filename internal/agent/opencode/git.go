package opencode

import "github.com/Neuvelia/tarmind/internal/agent/cliproc"

// Workspaces is the shared Git workspace evidence port (cliproc.Workspaces).
// The composition root supplies it over internal/gitstate, so this package
// imports no other adapter (R2).
type Workspaces = cliproc.Workspaces

// Observation compares the workspace with the baseline taken by Begin.
type Observation = cliproc.Observation

// evidence binds the shared Git evidence and control-file guard helpers to
// this adapter's opencode_workspace and opencode_git errors.
func (a Adapter) evidence() cliproc.GitEvidence {
	return cliproc.GitEvidence{Workspaces: a.Workspaces, Fail: fail}
}
