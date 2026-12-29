package api

import (
	"context"
	"path/filepath"
	"sync"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// Reasons a workspace count is unknown (ADR-0073). A closed set: the response
// never carries a path, Git's own text or an error message.
const (
	WorkspaceInvalid        = "invalid_workspace"
	WorkspaceMissing        = "missing"
	WorkspaceNotRepository  = "not_a_repository"
	WorkspaceGitUnavailable = "git_unavailable"
	WorkspaceTimeout        = "timeout"
	WorkspaceGitFailed      = "git_failed"
	WorkspaceFilterDriver   = "filter_driver"
	WorkspaceTooLarge       = "too_large"
)

const (
	workspaceStateBudget  = 5 * time.Second // whole count step of one validate
	workspaceStateWorkers = 4               // distinct workspaces counted at once
	statusCounted         = "counted"
	statusUnknown         = "unknown"
)

// WorkspaceCount is the number of changed paths in one working tree.
type WorkspaceCount struct{ Modified, Untracked int }

// WorkspaceCountFunc counts the uncommitted paths of the Git worktree rooted at
// workspace. A non-empty reason (one of the Workspace* codes) means the state is
// unknown and the count is meaningless. The composition root implements it with
// internal/gitstate; this package never starts Git itself.
type WorkspaceCountFunc func(ctx context.Context, workspace string) (WorkspaceCount, string)

// workspaceStateDTO is the read-only working-tree state of an Agent node that
// shares its checkout. Counts only: no path or content. Unknown is never 0:
// when Status is "unknown" the counts are absent and Reason says why.
type workspaceStateDTO struct {
	Status    string `json:"status"`
	Modified  *int   `json:"modified,omitempty"`
	Untracked *int   `json:"untracked,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

func countedState(c WorkspaceCount) *workspaceStateDTO {
	return &workspaceStateDTO{Status: statusCounted, Modified: &c.Modified, Untracked: &c.Untracked}
}

func unknownState(reason string) *workspaceStateDTO {
	switch reason {
	case WorkspaceInvalid, WorkspaceMissing, WorkspaceNotRepository, WorkspaceGitUnavailable, WorkspaceTimeout, WorkspaceFilterDriver, WorkspaceTooLarge:
	default:
		reason = WorkspaceGitFailed
	}
	return &workspaceStateDTO{Status: statusUnknown, Reason: reason}
}

// sharedWorkspaces maps each Agent node that shares the working tree (any
// isolation other than "worktree") to its workspace key. The key is the cleaned
// absolute path, or "" when the config value cannot name a workspace. The paths
// come from the granted graph only.
func sharedWorkspaces(def *graph.Definition) map[string]string {
	out := map[string]string{}
	for id, n := range def.Nodes {
		if n.Type != "agent" || n.Config["isolation"] == "worktree" {
			continue
		}
		key := ""
		if ws, ok := n.Config["workspace"].(string); ok && filepath.IsAbs(ws) {
			key = filepath.Clean(ws)
		}
		out[id] = key
	}
	return out
}

// countWorkspaces counts each distinct workspace once, concurrently, inside one
// shared time budget. A workspace the budget does not reach is unknown, not 0.
func (s *Server) countWorkspaces(ctx context.Context, keys []string) map[string]*workspaceStateDTO {
	ctx, cancel := context.WithTimeout(ctx, workspaceStateBudget)
	defer cancel()
	var mu sync.Mutex
	var wg sync.WaitGroup
	results := make(map[string]*workspaceStateDTO, len(keys))
	slots := make(chan struct{}, workspaceStateWorkers)
	for _, key := range keys {
		wg.Add(1)
		go func(key string) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			state := s.countOne(ctx, key)
			mu.Lock()
			results[key] = state
			mu.Unlock()
		}(key)
	}
	wg.Wait()
	return results
}

func (s *Server) countOne(ctx context.Context, key string) *workspaceStateDTO {
	if ctx.Err() != nil {
		return unknownState(WorkspaceTimeout)
	}
	count, reason := s.WorkspaceCount(ctx, key)
	if reason != "" {
		return unknownState(reason)
	}
	return countedState(count)
}

// addWorkspaceStates attaches workspace_state to the node_info of each shared
// Agent node of a granted graph. It does nothing for a path or unsaved-text
// validation (neither names a workspace the user granted), when no counter is
// configured, or for nodes that isolate into their own worktree.
func (s *Server) addWorkspaceStates(ctx context.Context, info map[string]nodeInfoDTO, def *graph.Definition, grant string) {
	if grant == "" || s.WorkspaceCount == nil {
		return
	}
	nodes := sharedWorkspaces(def)
	seen := map[string]bool{}
	var keys []string
	for _, key := range nodes {
		if key != "" && !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	states := s.countWorkspaces(ctx, keys)
	for id, key := range nodes {
		state := states[key]
		if key == "" {
			state = unknownState(WorkspaceInvalid)
		}
		entry := info[id]
		entry.WorkspaceState = state
		info[id] = entry
	}
}
