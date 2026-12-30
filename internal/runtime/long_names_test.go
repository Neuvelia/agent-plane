package runtime_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// The diagnostics of a refused run and of a refused resume carry a long graph
// ID shortened.
//
// roadmap: F0.2-AC6
func TestPreflightDiagnosticsShortenALongGraphID(t *testing.T) {
	long := strings.Repeat("n", 5*graph.MaxNodeIDLength)
	definition := approvalGraph()
	definition.ID = long
	_, runErr := runtime.Run(context.Background(), definition, nil, &scripted{}, runtime.Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}})

	waiting := approvalGraph()
	waiting.ID = long
	crash := liveRun(t, waiting).until(t, events.ApprovalRequested, "ask")
	_, _, resumeErr := crash.continueWith(t, resume.Selection{Retry: uncertainNodes(t, crash)}, nil, &scripted{})

	for name, err := range map[string]error{"run": runErr, "resume": resumeErr} {
		var refusal *run.PreflightError
		if !errors.As(err, &refusal) || len(refusal.Diagnostics.Diagnostics) != 1 {
			t.Fatalf("%s: %.300v", name, err)
		}
		if got, want := refusal.Diagnostics.Diagnostics[0].GraphID, strings.Repeat("n", 64)+"..."; got != want {
			t.Errorf("%s: graph_id = %.300q", name, got)
		}
	}
}
