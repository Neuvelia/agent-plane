package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// twoNodes are Agents a, limited to src/, and b, limited to docs/, that share
// the workspace dir. a runs first.
func twoNodes(dir string) *graph.Definition {
	definition := scopeDefinition(dir, "deny")
	work := definition.Nodes["work"]
	definition.Nodes = map[string]graph.NodeDefinition{}
	definition.Units = []string{"a", "b"}
	for id, allowed := range map[string]string{"a": "src/**", "b": "docs/**"} {
		node, loop := work, *work.Loop
		node.Config = graph.NodeConfig{"adapter": "fake", "task": id, "workspace": dir, "allowed_paths": []string{allowed}}
		loop.Gate.Config = graph.NodeConfig{"check_id": "scope", "kind": "changed_files_scope", "input": "candidate", "mode": "deny", "workspace": dir, "allowed_paths": []string{allowed}}
		node.Loop = &loop
		definition.Nodes[id] = node
	}
	return definition
}

// sharing runs write for the first attempt of every node.
func sharing(t *testing.T, write func(node string) error) runtime.Executor {
	t.Helper()
	adapter := newLoopAdapter()
	written := map[string]bool{}
	adapter.produce = func(_ context.Context, in agent.AgentExecutionInput, _ int) (agent.AgentExecutionOutput, error) {
		if !written[in.Task] {
			written[in.Task] = true
			if err := write(in.Task); err != nil {
				return agent.AgentExecutionOutput{}, err
			}
		}
		return agent.AgentExecutionOutput{RawMetadata: json.RawMessage(`{}`)}, nil
	}
	return compose(adapter)
}

func writeIn(dir string, files map[string]string) error {
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// untilRedCheck keeps the log up to the first red scope check of node.
func untilRedCheck(t *testing.T, log []events.Event, node string) []events.Event {
	t.Helper()
	i := slices.IndexFunc(log, func(e events.Event) bool {
		check, ok := e.Payload.(events.GateCheckPayload)
		return ok && e.NodeID == node && check.Verdict == events.CheckRed
	})
	if i < 0 {
		t.Fatalf("node %s has no red check", node)
	}
	return log[:i+1]
}

func scopeRefusal(t *testing.T, c crashed, selection resume.Selection) *resume.Refusal {
	t.Helper()
	_, err := resume.Build(c.log, observedFacts(t, c, selection), selection)
	var refusal *resume.Refusal
	if !errors.As(err, &refusal) || refusal.Code != resume.CodeScopeViolation {
		t.Fatalf("Build = %v, want %s", err, resume.CodeScopeViolation)
	}
	return refusal
}

// Nodes that share a workspace share HEAD: what a committed is in the baseline
// of b, so b has to be compared with the state before a.
func TestResumeNeverAcceptsAForbiddenFileThatAnotherNodeCommitted(t *testing.T) {
	complete := func(log []events.Event) []events.Event { return log }
	for name, record := range map[string]func([]events.Event) []events.Event{
		"complete records": complete, "incomplete records": omittingPaths, "records without a path": namingNoPath,
	} {
		t.Run(name, func(t *testing.T) { committedByAnotherNode(t, record) })
	}
}

// committedByAnotherNode runs that story with the records of the red checks as
// record leaves them.
func committedByAnotherNode(t *testing.T, record func([]events.Event) []events.Event) {
	t.Helper()
	dir := scopeRepo(t)
	definition, values := twoNodes(dir), &valueShelf{}
	first := &failingLog{}
	committing := sharing(t, func(node string) error {
		if node != "a" {
			return nil
		}
		if err := writeIn(dir, map[string]string{"outside.go": "forbidden-1"}); err != nil {
			return err
		}
		scopeGit(t, dir, "add", "outside.go")
		scopeGit(t, dir, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "agent")
		return nil
	})
	if _, err := runtime.Run(context.Background(), definition, nil, committing, baseOptions(first, values)); err != nil {
		t.Fatal(err)
	}
	c := crashed{definition: definition, log: record(untilRedCheck(t, first.accepted, "a")), values: values}
	scopeGit(t, dir, "restore", "--source=HEAD~1", "--staged", "--worktree", "--", "outside.go")

	retryA := resume.Selection{Retry: []string{"a"}}
	second := &failingLog{}
	writingB := sharing(t, func(node string) error {
		if node == "a" {
			return writeIn(dir, map[string]string{"src/a.go": "accepted"})
		}
		return writeIn(dir, map[string]string{"outside.go": "forbidden-2"})
	})
	if _, err := runtime.Resume(context.Background(), definition, c.resumption(t, observedFacts(t, c, retryA), retryA), writingB, baseOptions(second, values)); err != nil {
		t.Fatal(err)
	}
	c.log = slices.Concat(c.log, record(untilRedCheck(t, second.accepted, "b")))

	retryB := resume.Selection{Retry: []string{"b"}}
	scopeGit(t, dir, "restore", "--source=HEAD", "--staged", "--worktree", "--", "outside.go")
	scopeRefusal(t, c, retryB)
	scopeGit(t, dir, "restore", "--source=HEAD~1", "--staged", "--worktree", "--", "outside.go")
	if _, err := resume.Build(c.log, observedFacts(t, c, retryB), retryB); err != nil {
		t.Fatalf("Build with the state before a: %v", err)
	}
}

// acceptedThenRed runs a to acceptance with changes in src/ and keeps the log up
// to the red check of b, which wrote files.
func acceptedThenRed(t *testing.T, files map[string]string) (crashed, string) {
	t.Helper()
	dir := scopeRepo(t)
	definition, values := twoNodes(dir), &valueShelf{}
	log := &failingLog{}
	executor := sharing(t, func(node string) error {
		if node == "a" {
			return writeIn(dir, map[string]string{"src/a.go": "accepted", "src/new.go": "accepted"})
		}
		return writeIn(dir, files)
	})
	if _, err := runtime.Run(context.Background(), definition, nil, executor, baseOptions(log, values)); err != nil {
		t.Fatal(err)
	}
	return crashed{definition: definition, log: untilRedCheck(t, log.accepted, "b"), values: values}, dir
}

// The baseline commit does not hold the accepted work of a: it is never said to
// restore it, and what a was allowed to change is not listed as a leftover.
func TestScopeRefusalKeepsTheAcceptedWorkOfAnotherNode(t *testing.T) {
	selection := resume.Selection{Retry: []string{"b"}}
	c, dir := acceptedThenRed(t, map[string]string{"src/a.go": "overwritten by b"})
	refusal := scopeRefusal(t, c, selection)
	want := []resume.LeftoverPath{{NodeID: "b", Path: "src/a.go", AcceptedBy: "a"}}
	if !slices.Equal(refusal.Paths, want) {
		t.Fatalf("paths = %+v, want %+v", refusal.Paths, want)
	}
	if strings.Contains(refusal.Detail, "git --literal-pathspecs") || !strings.Contains(refusal.Detail, "accepted work of node a") {
		t.Fatalf("detail = %q", refusal.Detail)
	}
	scopeGit(t, dir, "restore", "--source=HEAD", "--worktree", "--", "src/a.go")
	plan, err := resume.Build(c.log, observedFacts(t, c, selection), selection)
	if err != nil || !strings.Contains(plan.Warnings[0].Text, "accepted work of node a") {
		t.Fatalf("Build = %+v, %v", plan.Warnings, err)
	}
}

func TestIncompleteRecordDoesNotListTheAcceptedWorkOfAnotherNode(t *testing.T) {
	selection := resume.Selection{Retry: []string{"b"}}
	c, _ := acceptedThenRed(t, map[string]string{"outside.go": "forbidden"})
	c.log = omittingPaths(c.log)
	refusal := scopeRefusal(t, c, selection)
	want := []resume.LeftoverPath{{NodeID: "b", Path: "outside.go"}}
	if !slices.Equal(refusal.Paths, want) || !strings.Contains(refusal.Detail, "accepted node a") || !strings.Contains(refusal.Detail, "not checked") {
		t.Fatalf("refusal = %+v", refusal)
	}
}

// omittingPaths says that the last scope check did not list every path.
func omittingPaths(log []events.Event) []events.Event {
	log = slices.Clone(log)
	check := log[len(log)-1].Payload.(events.GateCheckPayload)
	check.Evidence = append(slices.Clone(check.Evidence), events.GateEvidence{Kind: "changed_files_scope", Source: "git", Omitted: 3})
	log[len(log)-1].Payload = check
	return log
}

// namingNoPath says that the last scope check listed none of its paths.
func namingNoPath(log []events.Event) []events.Event {
	log = omittingPaths(log)
	check := log[len(log)-1].Payload.(events.GateCheckPayload)
	check.Evidence = check.Evidence[len(check.Evidence)-1:]
	log[len(log)-1].Payload = check
	return log
}
