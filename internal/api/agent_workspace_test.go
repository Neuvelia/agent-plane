package api

import (
	"net/http"
	"testing"
)

// #210 D1=A: the graph file is the contract for the Agent workspace, so
// POST /runs has no per-run override. The key is refused like any unknown field
// and nothing starts; the same body without it reaches the StartFunc.
func TestStartRefusesAPerRunAgentWorkspace(t *testing.T) {
	for _, value := range []string{`"shared"`, `"worktree"`, `null`} {
		s, recorder, post := concurrencyServer(t, 3)
		status, refusal := post(`{"graph_path":"/g.yaml","agent_workspace":` + value + `}`)
		if status != http.StatusBadRequest || refusal.Error.Code != "bad_request" {
			t.Fatalf("agent_workspace %s: %d %+v, want 400 bad_request", value, status, refusal.Error)
		}
		if recorder.calls != 0 {
			t.Fatalf("agent_workspace %s reached the StartFunc", value)
		}
		if runs, err := s.Store.List(); err != nil || len(runs) != 0 {
			t.Fatalf("agent_workspace %s left runs %v (%v)", value, runs, err)
		}
		if post(`{"graph_path":"/g.yaml"}`); recorder.calls != 1 {
			t.Fatalf("the same body without agent_workspace: start called %d times, want 1", recorder.calls)
		}
	}
}
