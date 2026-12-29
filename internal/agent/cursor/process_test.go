//go:build darwin || linux

package cursor

import (
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/adaptertest"
	"github.com/Neuvelia/tarmind/internal/proctree"
)

// roadmap: F1.2d-AC5
func TestOwnedChildCancellationAndOrdinaryExit(t *testing.T) {
	adaptertest.CheckOwnedChildCleanup(t, adaptertest.OwnedChildFixture{
		Finish: emit(recResult),
		New: func(t *testing.T, body string) (agent.AgentAdapter, string) {
			return Adapter{configBoundary: tempRoot(t), Workspaces: testWorkspaces{}, Binary: fake(t, body), Termination: proctree.Policy{Grace: 200 * time.Millisecond}}, repo(t)
		},
	})
}
