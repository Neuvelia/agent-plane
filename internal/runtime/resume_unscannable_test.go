package runtime_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// A resume in enforce mode after the Git work tree of the granted node a is
// gone (#455 decision 1): it matters only when a runs again. Kept, a receives no
// secret and changes nothing, so the rest of the run goes on.
//
// roadmap: F3.9-AC12
func TestResumeNeedsAScannableWorkspaceOnlyForANodeThatRunsAgain(t *testing.T) {
	const plain = "  b:\n    type: shell\n    config: {command: /bin/true}\n"
	for node, refused := range map[string]bool{"a": true, "b": false} {
		t.Run("retry "+node, func(t *testing.T) {
			definition := workspaceGraph(t, "{mode: enforce, defaults: {network: on}}", grantedNode("a")+plain)
			log, values := &failingLog{}, &valueShelf{}
			options := resumableOptions(log, nil)
			options.MaxConcurrency = 1 // a finishes before b starts
			options.AcceptedValues, options.SecretResolver, options.WorkspaceScanner = values, tokenResolver{}, &fakeScanner{}
			options.Policy = runtime.PolicyOptions{Prober: fakeFacts{permissions.Facts{GitEvidence: true}}, WorkTrees: everyWorkTree{}, Paths: absoluteRoots{}}
			if _, err := runtime.Run(context.Background(), definition, nil, &recordingExecutor{}, options); err != nil {
				t.Fatal(err)
			}
			started := slices.IndexFunc(log.accepted, func(e events.Event) bool { return e.Type == events.NodeStarted && e.NodeID == node })
			if started < 0 {
				t.Fatalf("%s did not start", node)
			}
			c := crashed{definition: definition, log: log.accepted[:started+1], values: values}

			options.Persist, options.Policy.WorkTrees = (&failingLog{}).persist, namedWorkTrees{}
			result, err := runtime.Resume(context.Background(), definition, c.resumption(t, c.facts(), resume.Selection{Retry: []string{node}}), &recordingExecutor{}, options)
			var refusal *run.PreflightError
			if errors.As(err, &refusal) != refused || !refused && (err != nil || result.State != run.RunSucceeded) {
				t.Fatalf("refused = %v, want %t; state %s", err, refused, result.State)
			}
		})
	}
}
