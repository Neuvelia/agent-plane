package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"agentplane/internal/adapter/system"
	"agentplane/internal/adapter/yamlgraph"
	"agentplane/internal/agent"
	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/resume"
	"agentplane/internal/gitstate"
	"agentplane/internal/runtime"
)

// deniedThenInterrupted runs an Agent that writes outside its scope and keeps
// the log up to the red check of the first attempt, as if the process had died
// before the correction.
func deniedThenInterrupted(t *testing.T) (crashed, string) {
	t.Helper()
	dir := scopeRepo(t)
	adapter := newLoopAdapter()
	adapter.produce = func(context.Context, agent.AgentExecutionInput, int) (agent.AgentExecutionOutput, error) {
		if err := os.WriteFile(filepath.Join(dir, "outside.go"), []byte("forbidden"), 0o600); err != nil {
			return agent.AgentExecutionOutput{}, err
		}
		return agent.AgentExecutionOutput{RawMetadata: json.RawMessage(`{}`)}, nil
	}
	definition := scopeDefinition(dir, "deny")
	log, values := &failingLog{}, &valueShelf{}
	options := runtime.Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}, Persist: log.persist, AcceptedValues: values}
	if _, err := runtime.Run(context.Background(), definition, nil, compose(adapter), options); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(log.accepted, func(e events.Event) bool { return e.Type == events.GateCheck })
	return crashed{definition: definition, log: log.accepted[:i+1], values: values}, dir
}

// A retry starts with a new baseline, so a file the abandoned node run wrote
// outside its scope would be in no check of the new one (F3.3-Q14).
func TestResumeRefusesARetryThatWouldHideARedScopeCheck(t *testing.T) {
	c, dir := deniedThenInterrupted(t)
	selection := resume.Selection{Retry: []string{"work"}}
	observed := func() resume.Facts {
		facts := c.facts()
		entries, err := resume.RetryLeftovers(c.log, c.definition, selection.Retry)
		if err != nil {
			t.Fatal(err)
		}
		if facts.Leftovers, err = gitstate.ObserveRetryLeftovers(context.Background(), c.definition, entries); err != nil {
			t.Fatal(err)
		}
		return facts
	}
	_, err := resume.Build(c.log, observed(), selection)
	var refusal *resume.Refusal
	want := []resume.LeftoverPath{{NodeID: "work", Path: "outside.go"}}
	if !errors.As(err, &refusal) || refusal.Code != resume.CodeScopeViolation || !slices.Equal(refusal.Paths, want) {
		t.Fatalf("Build = %v, want %s for outside.go", err, resume.CodeScopeViolation)
	}
	// Staged and then restored only in the working tree, the change is still one.
	scopeGit(t, dir, "add", "outside.go")
	scopeGit(t, dir, "restore", "--source=HEAD", "--worktree", "--", "outside.go")
	if _, err := resume.Build(c.log, observed(), selection); !errors.As(err, &refusal) {
		t.Fatalf("Build with a staged change = %v", err)
	}
	scopeGit(t, dir, "restore", "--source=HEAD", "--staged", "--worktree", "--", "outside.go")
	if _, err := resume.Build(c.log, observed(), selection); err != nil {
		t.Fatalf("Build after the file was restored: %v", err)
	}
}

// scopedThenHuman is an Agent limited to src/ followed by its approval.
func scopedThenHuman() *graph.Definition {
	definition := radiusGraph()
	work := definition.Nodes["work"]
	work.Type, work.Config = "agent", graph.NodeConfig{"allowed_paths": []string{"src/"}}
	definition.Nodes["work"] = work
	return definition
}

func evidenceExecutor(paths ...string) composition {
	return composition{hook: func(context.Context, string, graph.NodeDefinition, map[string]graph.Value, runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
		evidence := &events.NodeEvidencePayload{AdapterID: "fake", AdapterVersion: "1", ChangedFiles: []events.ChangedFile{}}
		for _, path := range paths {
			evidence.ChangedFiles = append(evidence.ChangedFiles, events.ChangedFile{Path: path, Provenance: "observed"})
		}
		return map[string]graph.Value{"value": graph.NewStringValue("done")}, evidence, nil
	}}
}

// The approval asked after a retry names what the abandoned node run changed
// outside the scope, as the uninterrupted run would (F3.3-Q14).
func TestResumeInheritsAnAbandonedScopeViolationIntoTheBlastRadius(t *testing.T) {
	definition := scopedThenHuman()
	log, values := &failingLog{}, &valueShelf{}
	options := baseOptions(log, values)
	options.Decisions = approveAll{}
	if _, err := runtime.Run(context.Background(), definition, nil, evidenceExecutor("outside.go"), options); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(log.accepted, func(e events.Event) bool { return e.Type == events.NodeEvidence })
	c := crashed{definition: definition, log: log.accepted[:i+1], values: values}
	resumed := &failingLog{}
	options = baseOptions(resumed, values)
	options.Decisions = approveAll{}
	if _, err := runtime.Resume(context.Background(), definition, c.retry(t, "work"), evidenceExecutor(), options); err != nil {
		t.Fatal(err)
	}
	want := events.BlastRadiusReason{Code: events.BlastRadiusScopeViolation, NodeID: "work", Path: "outside.go"}
	if got := approvalRadius(t, resumed.accepted); got.Level != events.BlastRadiusL3 || !slices.Contains(got.Reasons, want) {
		t.Fatalf("blast radius after the retry = %+v, live = %+v", got, approvalRadius(t, log.accepted))
	}
}

// A node that an earlier resume retried stays kept, and what its abandoned node
// run changed still counts in a later one (F3.3-Q14).
func TestResumeInheritsIntoAKeptNodeThatAnEarlierResumeRetried(t *testing.T) {
	definition := scopedThenHuman()
	log, values := &failingLog{}, &valueShelf{}
	options := baseOptions(log, values)
	options.Decisions = approveAll{}
	if _, err := runtime.Run(context.Background(), definition, nil, evidenceExecutor("outside.go"), options); err != nil {
		t.Fatal(err)
	}
	cut := func(all []events.Event, kind events.Type) []events.Event {
		return all[:slices.IndexFunc(all, func(e events.Event) bool { return e.Type == kind && e.NodeID == "work" })+1]
	}
	first := crashed{definition: definition, log: cut(log.accepted, events.NodeEvidence), values: values}
	second := &failingLog{}
	options = baseOptions(second, values)
	options.Decisions = approveAll{}
	if _, err := runtime.Resume(context.Background(), definition, first.retry(t, "work"), evidenceExecutor(), options); err != nil {
		t.Fatal(err)
	}
	all := slices.Concat(first.log, second.accepted)
	again := crashed{definition: definition, log: cut(all, events.NodeFinished), values: values}
	third := &failingLog{}
	options = baseOptions(third, values)
	options.Decisions = approveAll{}
	if _, err := runtime.Resume(context.Background(), definition, again.retry(t), evidenceExecutor(), options); err != nil {
		t.Fatal(err)
	}
	want := events.BlastRadiusReason{Code: events.BlastRadiusScopeViolation, NodeID: "work", Path: "outside.go"}
	if got := approvalRadius(t, third.accepted); got.Level != events.BlastRadiusL3 || !slices.Contains(got.Reasons, want) {
		t.Fatalf("blast radius in the second resume = %+v", got)
	}
}
