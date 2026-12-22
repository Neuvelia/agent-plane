package runtime_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"agentplane/internal/agent"
	"agentplane/internal/domain/run"
	"agentplane/internal/gitstate"
	"agentplane/internal/runtime"
)

// ADR-0082 section 1a: Git calls made for an isolated node use the line endings
// preflight read; a node in the shared checkout keeps the controlled defaults.
func TestIsolationLineEndingsReachIsolatedNodesOnly(t *testing.T) {
	settings, err := gitstate.NewLineEndings("input", "")
	if err != nil {
		t.Fatal(err)
	}
	var seen sync.Map
	dir := t.TempDir()
	a := newLoopAdapter()
	a.produce = func(ctx context.Context, in agent.AgentExecutionInput, _ int) (agent.AgentExecutionOutput, error) {
		// Exit status 1, and so an empty value, means the key is not set.
		result, _ := gitstate.Run(ctx, dir, gitstate.RunOptions{}, "config", "--get", "core.autocrlf")
		seen.Store(in.Task, strings.TrimSpace(string(result.Stdout)))
		return agent.AgentExecutionOutput{RawMetadata: []byte(`{"ok":true}`)}, nil
	}
	options := isolationOptions(&fakeWorkspaces{root: t.TempDir(), lineEndings: settings})
	result, err := runtime.Run(context.Background(), unitGraph(t.TempDir(), []string{"a", "b"}, "a"), nil, compose(a), options)
	if err != nil || result.State != run.RunSucceeded {
		t.Fatalf("state=%s err=%v failure=%+v", result.State, err, result.Failure)
	}
	isolated, _ := seen.Load("a")
	shared, _ := seen.Load("b")
	if isolated != "input" || shared != "" {
		t.Fatalf("isolated node saw %q, shared node saw %q", isolated, shared)
	}
}
