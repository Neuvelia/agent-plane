//go:build darwin || linux

package opencode

import (
	"testing"
	"time"

	"agentplane/internal/agent"
	"agentplane/internal/agent/adaptertest"
	"agentplane/internal/proctree"
)

// roadmap: F1.2g-AC5
func TestOwnedChildCancellationAndOrdinaryExit(t *testing.T) {
	adaptertest.CheckOwnedChildCleanup(t, adaptertest.OwnedChildFixture{
		Finish: emit(recAnswer, recResult),
		New: func(t *testing.T, body string) (agent.AgentAdapter, string) {
			return Adapter{Workspaces: testWorkspaces{}, Model: testModel, configBoundary: tempRoot(t), Binary: fake(t, body), Termination: proctree.Policy{Grace: 200 * time.Millisecond}}, repo(t)
		},
	})
}
