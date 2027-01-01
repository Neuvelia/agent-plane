package runtime_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// leakInterruptedAfter runs a granted node that leaves its secret in the
// workspace and keeps the log up to the first event that last accepts.
func leakInterruptedAfter(t *testing.T, policy string, last func(events.Event) bool) crashed {
	t.Helper()
	definition := workspaceGraph(t, policy, grantedNode("a"))
	log, values := &failingLog{}, &valueShelf{}
	options := resumableOptions(log, nil)
	options.AcceptedValues, options.SecretResolver = values, tokenResolver{}
	options.WorkspaceScanner = &fakeScanner{report: leakReport("leak.txt")}
	options.Policy = runtime.PolicyOptions{Prober: fakeFacts{permissions.Facts{GitEvidence: true}}, WorkTrees: everyWorkTree{}, Paths: absoluteRoots{}}
	if _, err := runtime.Run(context.Background(), definition, nil, &recordingExecutor{}, options); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(log.accepted, last)
	if i < 0 {
		t.Fatal("the run did not record the event")
	}
	return crashed{definition: definition, log: log.accepted[:i+1], values: values}
}

func redCheckOf(kind events.CheckKind) func(events.Event) bool {
	return func(e events.Event) bool {
		check, ok := e.Payload.(events.GateCheckPayload)
		return ok && check.Kind == kind && check.Verdict == events.CheckRed
	}
}

// A retry opens a new scan window, which would not see the file, and turn the
// recorded red result into a succeeded run (ADR-0070, 2026-12-27).
func TestResumeRefusesToRunANodeAgainThatTheEnforcedPolicyBlocked(t *testing.T) {
	const enforce = "{mode: enforce, defaults: {network: on}}"
	isViolation := func(e events.Event) bool { return e.Type == events.PolicyViolation }
	retry := resume.Selection{Retry: []string{"a"}}
	for name, last := range map[string]func(events.Event) bool{
		"after the secret check": redCheckOf(events.CheckSecretInWorkspace),
		"after the violation":    isViolation,
		"after the policy check": redCheckOf(events.CheckExecutionPolicy),
	} {
		t.Run(name, func(t *testing.T) {
			c := leakInterruptedAfter(t, enforce, last)
			_, err := resume.Build(c.log, c.facts(), retry)
			var refusal *resume.Refusal
			want := []resume.LeftoverPath{{NodeID: "a", Path: "leak.txt"}}
			if !errors.As(err, &refusal) || refusal.Code != resume.CodePolicyBlocked || !slices.Equal(refusal.Paths, want) {
				t.Fatalf("Build = %v, want %s for leak.txt", err, resume.CodePolicyBlocked)
			}
			// The block does not show who wrote the file (#722).
			if !strings.Contains(refusal.Detail, "if the node wrote it") {
				t.Fatalf("advice: %s", refusal.Detail)
			}
		})
	}
	audited := leakInterruptedAfter(t, "{mode: audit}", isViolation)
	if _, err := resume.Build(audited.log, audited.facts(), retry); err != nil {
		t.Fatalf("audit mode only records: %v", err)
	}
}
