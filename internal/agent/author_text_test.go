package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// An adapter name outside the identifier grammar may be a pasted value.
func TestUnregisteredAdapterErrorQuotesOnlyAnIdentifier(t *testing.T) {
	for adapter, want := range map[string]string{
		"other":             `agent node "work" adapter "other": unavailable: adapter "other" is not registered in this runner`,
		"TOKEN=sk-Live9f3Q": `agent node "work" adapter <invalid identifier>: unavailable: adapter <invalid identifier> is not registered in this runner`,
	} {
		node := graph.NodeDefinition{Type: "agent", Config: graph.NodeConfig{"adapter": adapter, "workspace": t.TempDir(), "task": "x"}}
		_, err := (Executor{}).ExecuteNode(context.Background(), "work", node, nil)
		if err == nil || err.Error() != want {
			t.Errorf("error = %v, want %s", err, want)
		}
	}
	unread := (&ExecutionError{NodeID: "work", Kind: ErrorInvalidInput}).Error()
	if !strings.Contains(unread, `adapter "": invalid_input`) {
		t.Errorf("error before the adapter is read = %s", unread)
	}
}
