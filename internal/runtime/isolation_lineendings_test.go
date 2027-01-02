package runtime_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/gitstate"
	"github.com/Neuvelia/tarmind/internal/runtime"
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

// lineEndingRunner records the core.autocrlf that Git sees in every execution.
type lineEndingRunner struct {
	shellRunner
	dir  string
	seen *[]string
}

func (e lineEndingRunner) ExecuteNodeObserved(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	result, _ := gitstate.Run(ctx, e.dir, gitstate.RunOptions{}, "config", "--get", "core.autocrlf")
	*e.seen = append(*e.seen, n.Type+"="+strings.TrimSpace(string(result.Stdout)))
	return e.shellRunner.ExecuteNodeObserved(ctx, id, n, in, o)
}

func TestIsolationLineEndingsReachTheCheckBaseline(t *testing.T) {
	requirePOSIXShell(t)
	settings, err := gitstate.NewLineEndings("input", "")
	if err != nil {
		t.Fatal(err)
	}
	src, manager := shellRepo(t), newGitWorkspaces(t)
	var seen []string // one node, so executions never overlap
	runner := lineEndingRunner{shellRunner: shellRunner{agents: compose(newLoopAdapter())}, dir: t.TempDir(), seen: &seen}
	result := runBaselined(t, context.Background(), isolatedBaseline(src, "test -f made.txt"), runner, gitOptions(withLineEndings{manager, settings}, ""))
	requireSucceeded(t, result)
	if want := []string{"gate=input", "shell=input", "gate=input"}; !slices.Equal(seen, want) {
		t.Fatalf("executions saw %v, want %v", seen, want)
	}
}

// A resumed run reads the settings again in its own preflight.
func TestIsolationLineEndingsReachARetriedNodeOfAResumedRun(t *testing.T) {
	requirePOSIXShell(t)
	settings, err := gitstate.NewLineEndings("input", "")
	if err != nil {
		t.Fatal(err)
	}
	c, facts, _ := cutIsolatedUnit(t)
	var seen []string // one node, so executions never overlap
	runner := lineEndingRunner{shellRunner: shellRunner{agents: compose(newLoopAdapter())}, dir: t.TempDir(), seen: &seen}
	options := baseOptions(&failingLog{}, c.values)
	options.Workspaces = &resumingWorkspaces{fakeWorkspaces: &fakeWorkspaces{root: t.TempDir(), lineEndings: settings}}
	retry := c.resumption(t, facts, resume.Selection{Retry: []string{"a"}})
	if _, err := runtime.Resume(context.Background(), c.definition, retry, runner, options); err != nil {
		t.Fatal(err)
	}
	if len(seen) == 0 || seen[0] != "shell=input" {
		t.Fatalf("executions saw %v", seen)
	}
}

// withLineEndings reports settings as if preflight had read them.
type withLineEndings struct {
	*gitWorkspaces
	settings gitstate.LineEndings
}

func (w withLineEndings) Preflight(ctx context.Context, source string) (runtime.WorkspaceSource, error) {
	result, err := w.gitWorkspaces.Preflight(ctx, source)
	result.LineEndings = w.settings
	return result, err
}
