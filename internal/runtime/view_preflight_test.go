package runtime_test

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// roadmap: F3.1b-AC12
func TestViewPreflightRefusesEveryNodeThatCannotHaveOne(t *testing.T) {
	src := viewRepo(t)
	writer := func() graph.NodeDefinition { return writerNode(src, "true") }
	configured := func(n graph.NodeDefinition, key string, value any) graph.NodeDefinition {
		config := graph.NodeConfig{key: value}
		for k, v := range n.Config {
			if k != key {
				config[k] = v
			}
		}
		n.Config = config
		return n
	}
	pair := func(consumer graph.NodeDefinition) *graph.Definition {
		return viewGraph(map[string]graph.NodeDefinition{"a": writer(), "n": consumer}, "a>n")
	}
	gate := func(kind string) graph.NodeDefinition {
		return graph.NodeDefinition{Type: "gate", Config: graph.NodeConfig{"check_id": "c", "kind": kind, "cwd": src, "workspace_view": "integrated"}}
	}
	sharedAgent := unitGraph(src, []string{"n"}).Nodes["n"]
	human := graph.NodeDefinition{Type: "human", Config: graph.NodeConfig{"prompt": "ok?", "workspace_view": "integrated"}, Outputs: map[string]graph.PortDefinition{"decision": {Type: graph.ValueTypeString, Required: true}}}
	loopShell := configured(writer(), "workspace_view", "integrated")
	gateInLoop := writer()
	loop := *gateInLoop.Loop
	loop.Gate.Config = configured(graph.NodeDefinition{Config: loop.Gate.Config}, "workspace_view", "integrated").Config
	gateInLoop.Loop = &loop
	for name, tc := range map[string]struct {
		d       *graph.Definition
		mention string
		code    string // E_WORKSPACE_VIEW when empty
	}{
		"invalid value":            {pair(configured(viewShell(src, "true"), "workspace_view", "both")), "both", ""},
		"not text":                 {pair(configured(viewShell(src, "true"), "workspace_view", true)), "workspace_view", ""},
		"shared Agent, source":     {pair(configured(sharedAgent, "workspace_view", "source")), "workspace_view", ""},
		"shared Agent, integrated": {pair(configured(sharedAgent, "workspace_view", "integrated")), "workspace_view", ""},
		"Gate without a command":   {pair(gate("json_predicate")), "workspace_view", ""},
		"Human":                    {pair(human), "workspace_view", "E_HUMAN_INVALID"},
		"loop Shell":               {pair(loopShell), "F3.1c", ""},
		"Gate inside a loop":       {pair(gateInLoop), "workspace_view", "E_LOOP_PREFLIGHT"},
		"no upstream unit":         {viewGraph(map[string]graph.NodeDefinition{"a": writer(), "n": viewShell(src, "true")}), "upstream", ""},
		"relative directory":       {pair(viewShell("relative", "true")), "cwd", ""},
		"no directory":             {pair(viewShell("", "true")), "cwd", ""},
		"outside the repository":   {pair(viewShell(t.TempDir(), "true")), "cwd", ""},
		"test_command Gate":        {pair(gate("test_command")), "test_command", "E_GATE_KIND_LOOP_ONLY"},
	} {
		t.Run(name, func(t *testing.T) {
			result, err := runtime.Run(context.Background(), tc.d, nil, shellRunner{agents: compose(newLoopAdapter())}, gitOptions(newGitWorkspaces(t), ""))
			if err == nil {
				t.Fatalf("want a refusal before the run, got %v with %d events", err, len(result.Events))
			}
			var refused *run.PreflightError
			want := cmp.Or(tc.code, "E_WORKSPACE_VIEW")
			if !errors.As(err, &refused) || refused.Diagnostics.Diagnostics[0].Code != want {
				t.Fatalf("want %s, got %v", want, err)
			}
			if !strings.Contains(err.Error(), tc.mention) {
				t.Fatalf("error does not mention %q: %v", tc.mention, err)
			}
			if len(result.Events) != 0 || viewRefs(t, src) != "" || isoGit(t, src, "for-each-ref", "refs/tarmind/") != "" {
				t.Fatal("the refused run left events or refs")
			}
		})
	}
}

// A manager that cannot build views refuses the graph instead of running the
// consumer on the source.
// roadmap: F3.1b-AC12
func TestViewPreflightNeedsAViewBuilder(t *testing.T) {
	d := unitGraph(filepath.Join(t.TempDir(), "nonexistent"), []string{"a", "d"}, "a", "d")
	n := d.Nodes["d"]
	n.Config["workspace_view"] = "integrated"
	n.Inputs = map[string]graph.PortDefinition{"from_a": {Type: graph.ValueTypeJSON, Required: true}}
	d.Nodes["d"] = n
	d.Edges = []graph.EdgeDefinition{{From: "a.outputs.raw_metadata", To: "d.inputs.from_a"}}
	requirePreflightFailure(t, d, isolationOptions(&fakeWorkspaces{}), "view")
}

// Without the key nothing about views appears, and no view is built.
// roadmap: F3.1b-AC6
func TestRunWithoutViewsRecordsNothingAboutThem(t *testing.T) {
	src := viewRepo(t)
	for name, set := range map[string]any{"no key": nil, "source": "source"} {
		t.Run(name, func(t *testing.T) {
			consumer := viewShell(src, "cat a.txt")
			delete(consumer.Config, "workspace_view")
			if set != nil {
				consumer.Config["workspace_view"] = set
			}
			d := viewGraph(map[string]graph.NodeDefinition{"a": writerNode(src, "printf 'by a\\n' >a.txt"), "n": consumer}, "a>n")
			manager := &scriptedViews{gitWorkspaces: newGitWorkspaces(t)}
			result, err := runtime.Run(context.Background(), d, nil, shellRunner{agents: compose(newLoopAdapter())}, gitOptions(manager, ""))
			if err != nil {
				t.Fatal(err)
			}
			isolation := requireSucceeded(t, result)
			if manager.builds != 0 || len(isolation.Views) != 0 || viewRefs(t, src) != "" || stdoutOf(t, result, "n") != "a\n" {
				t.Fatalf("builds %d views %+v", manager.builds, isolation.Views)
			}
			if len(ofType(result.Events, events.WorkspacePrepared, "n")) != 0 {
				t.Fatal("n got a worktree")
			}
			prepared := ofType(result.Events, events.WorkspacePrepared, "a")[0].Payload.(events.WorkspacePreparedPayload)
			released := releasedOf(t, result, "a")
			if prepared.ViewCommit != "" || prepared.ViewRef != "" || !slices.Equal(prepared.UpstreamUnits, nil) || released.View {
				t.Fatalf("prepared %+v released %+v", prepared, released)
			}
		})
	}
}
