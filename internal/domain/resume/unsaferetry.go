package resume

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// A resume in enforce mode searches the shared workspace of each retried node
// for the secrets of the node before it writes anything (ADR-0029, amendment
// 2026-12-31). What it finds refuses the resume, so the run stays interrupted
// with its accepted work.

// UnsafeRetry says why the enforced policy does not let one node run again over
// the files its workspace holds now.
type UnsafeRetry struct {
	NodeID string
	// Reason is events.PolicyReasonSecretInWorkspace or
	// events.PolicyReasonScanUnobserved.
	Reason string
	// Files hold the value, or could not be read. They are relative to the
	// workspace and already redacted; Omitted counts those left out.
	Files   []string
	Omitted uint64
	// Cause says why nothing was searched when no file is to blame.
	Cause string
}

// RefuseRetries is the refusal of a resume whose retried nodes are blocked by
// what their workspaces hold. nodes is sorted by node and not empty.
func RefuseRetries(nodes []UnsafeRetry) *Refusal {
	refusal := &Refusal{Code: CodeSecretSearch}
	var found, advice []string
	for _, node := range nodes {
		refusal.Nodes = append(refusal.Nodes, node.NodeID)
		for _, file := range node.Files {
			refusal.Paths = append(refusal.Paths, LeftoverPath{NodeID: node.NodeID, Path: file})
		}
		found = append(found, "node "+node.NodeID+": "+node.text())
		if text := node.advice(); !slices.Contains(advice, text) {
			advice = append(advice, text)
		}
	}
	refusal.Detail = "before a node runs again, its workspace is searched for the secrets of the node, and the execution policy does not let it start (" +
		strings.Join(found, "; ") + "). " + strings.Join(advice, ". ") +
		". Then resume again: nothing was started or recorded, the run stays interrupted and its accepted work is kept"
	return refusal
}

func (u UnsafeRetry) text() string {
	if len(u.Files) == 0 && u.Cause != "" {
		return u.Reason + ", " + u.Cause
	}
	text := u.Reason
	if len(u.Files) > 0 {
		text += " " + quotedPaths(u.Files)
	}
	if u.Omitted > 0 {
		text += fmt.Sprintf(" (%d more not named)", u.Omitted)
	}
	return text
}

func (u UnsafeRetry) advice() string {
	switch {
	case u.Reason == events.PolicyReasonSecretInWorkspace:
		return "Remove the value of the secret from the named files; a file whose name is withheld has the value in its name. " +
			"The search does not say who wrote a file"
	case len(u.Files) > 0:
		return "Make the files that could not be read readable, or remove what is not a regular file"
	}
	return "Correct what kept the workspace from being searched"
}
