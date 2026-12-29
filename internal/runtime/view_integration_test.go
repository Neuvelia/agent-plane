package runtime_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// viewRepo is isoRepo for the tests here, which all need a POSIX shell.
func viewRepo(t *testing.T) string {
	t.Helper()
	testenv.RequireExecutable(t, "/bin/sh")
	return isoRepo(t)
}

// writerNode is an isolated loop Shell that runs script and is accepted.
func writerNode(src, script string) graph.NodeDefinition {
	return isolatedShell(src, script+accept, 1)
}

// viewShell is a Shell without a loop that runs script in the view of its cwd.
func viewShell(cwd, script string) graph.NodeDefinition {
	return graph.NodeDefinition{
		Type:    "shell",
		Config:  graph.NodeConfig{"command": "/bin/sh", "args": []string{"-c", script}, "cwd": cwd, "workspace_view": "integrated"},
		Outputs: map[string]graph.PortDefinition{"stdout": {Type: graph.ValueTypeString}},
	}
}

// viewGraph connects nodes along "from>to" edges through their first output,
// and enrolls every isolated node as a unit.
func viewGraph(nodes map[string]graph.NodeDefinition, edges ...string) *graph.Definition {
	d := &graph.Definition{ID: "views", Inputs: map[string]graph.InputDefinition{}, Nodes: nodes, Edges: []graph.EdgeDefinition{}, Outputs: map[string]graph.OutputDefinition{}}
	for _, edge := range edges {
		from, to, _ := strings.Cut(edge, ">")
		port, kind := "json", graph.ValueTypeJSON
		switch {
		case nodes[from].Type == "agent":
			port = "raw_metadata"
		case nodes[from].Loop == nil:
			port, kind = "stdout", graph.ValueTypeString
		}
		n := nodes[to]
		inputs := map[string]graph.PortDefinition{"from_" + from: {Type: kind, Required: true}}
		for name, declared := range n.Inputs {
			inputs[name] = declared
		}
		n.Inputs = inputs
		nodes[to] = n
		d.Edges = append(d.Edges, graph.EdgeDefinition{From: graph.NodeOutputReference(from + ".outputs." + port), To: graph.NodeInputReference(to + ".inputs.from_" + from)})
	}
	for id, n := range nodes {
		if n.Config["isolation"] == "worktree" {
			d.Units = append(d.Units, id)
		}
	}
	slices.Sort(d.Units)
	return d
}

func runView(t *testing.T, d *graph.Definition, manager runtime.WorkspaceManager, policy runtime.RetainPolicy) run.Result {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	result, err := runtime.Run(ctx, d, nil, shellRunner{agents: compose(newLoopAdapter())}, gitOptions(manager, policy))
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func stdoutOf(t *testing.T, result run.Result, id string) string {
	t.Helper()
	for _, node := range result.Nodes {
		if node.NodeID != id {
			continue
		}
		for _, port := range node.Outputs {
			if port.Name == "stdout" {
				value, _ := port.Value.AsString()
				return value
			}
		}
	}
	t.Fatalf("node %s has no stdout; failure %+v", id, result.Failure)
	return ""
}

func releasedOf(t *testing.T, result run.Result, id string) events.WorkspaceReleasedPayload {
	t.Helper()
	found := ofType(result.Events, events.WorkspaceReleased, id)
	if len(found) != 1 {
		t.Fatalf("node %s: %d releases", id, len(found))
	}
	return found[0].Payload.(events.WorkspaceReleasedPayload)
}

func viewRefs(t *testing.T, src string) string {
	t.Helper()
	all := isoGit(t, src, "for-each-ref", "--format=%(refname)", "refs/tarmind/")
	var views []string
	for _, ref := range strings.Split(all, "\n") {
		if strings.Contains(ref, "/views/") {
			views = append(views, ref)
		}
	}
	return strings.Join(views, "\n")
}

// twoWriters is a and b writing different files, and n reading both.
func twoWriters(src, script string) *graph.Definition {
	return viewGraph(map[string]graph.NodeDefinition{
		"a": writerNode(src, "printf 'from-a\\n' >a.txt"),
		"b": writerNode(src, "printf 'from-b\\n' >new.txt"),
		"n": viewShell(src, script),
	}, "a>n", "b>n")
}

// roadmap: F3.1b-AC1, F3.1b-AC7, F3.1b-AC8, F3.1b-AC9, F3.1b-AC13
func TestViewShellSeesBothUpstreamWritersAndItsWritesAreDiscarded(t *testing.T) {
	for policy, want := range map[runtime.RetainPolicy]string{
		runtime.RetainNever: events.ReleaseViewCompleted, runtime.RetainFailed: events.ReleaseViewCompleted, runtime.RetainAlways: events.ReleasePolicyAlways,
	} {
		t.Run(string(policy), func(t *testing.T) {
			src := viewRepo(t)
			before := sourceFingerprint(t, src)
			manager := newGitWorkspaces(t)
			result := runView(t, twoWriters(src, "cat a.txt new.txt; echo junk >junk.txt; echo overwritten >a.txt"), manager, policy)
			isolation := requireSucceeded(t, result)
			if got := stdoutOf(t, result, "n"); got != "from-a\nfrom-b\n" {
				t.Fatalf("the view holds %q", got)
			}
			if after := sourceFingerprint(t, src); after != before {
				t.Fatalf("the source checkout changed:\n%s\n---\n%s", before, after)
			}
			if got := isoGit(t, src, "ls-tree", "--name-only", isolation.IntegratedCommit); strings.Contains(got, "junk") {
				t.Fatalf("a write into the view was integrated: %s", got)
			}
			if got := isoGit(t, src, "show", isolation.IntegratedCommit+":a.txt"); got != "from-a" {
				t.Fatalf("integrated a.txt = %q", got)
			}
			if len(isolation.Views) != 1 || isolation.Views[0].NodeID != "n" || !slices.Equal(isolation.Views[0].Units, []string{"a", "b"}) {
				t.Fatalf("views %+v", isolation.Views)
			}
			view := isolation.Views[0]
			if got := isoGit(t, src, "rev-parse", view.Ref); got != view.Commit {
				t.Fatalf("view ref at %s", got)
			}
			prepared := ofType(result.Events, events.WorkspacePrepared, "n")[0].Payload.(events.WorkspacePreparedPayload)
			if prepared.BaseSHA != isolation.BaseSHA || prepared.ViewCommit != view.Commit || prepared.ViewRef != view.Ref || !slices.Equal(prepared.UpstreamUnits, view.Units) {
				t.Fatalf("prepared %+v", prepared)
			}
			released := releasedOf(t, result, "n")
			if released.Reason != want || !released.View {
				t.Fatalf("released %+v", released)
			}
			_, err := os.Stat(released.Path)
			if kept := policy == runtime.RetainAlways; kept == errors.Is(err, os.ErrNotExist) {
				t.Fatalf("kept=%t, stat: %v", kept, err)
			}
			if policy == runtime.RetainAlways && (len(isolation.Retained) == 0 || isolation.Retained[len(isolation.Retained)-1].NodeID != "n") {
				t.Fatalf("retained %+v", isolation.Retained)
			}
		})
	}
}

// roadmap: F3.1b-AC9
func TestViewOfAFailedNodeFollowsRetention(t *testing.T) {
	for policy, want := range map[runtime.RetainPolicy]string{runtime.RetainNever: events.ReleasePolicyNever, runtime.RetainFailed: events.ReleaseError} {
		t.Run(string(policy), func(t *testing.T) {
			src := viewRepo(t)
			result := runView(t, twoWriters(src, "exit 3"), newGitWorkspaces(t), policy)
			released := releasedOf(t, result, "n")
			if result.State != run.RunFailed || released.Reason != want || !released.View {
				t.Fatalf("state %s released %+v", result.State, released)
			}
			_, err := os.Stat(released.Path)
			if kept := policy == runtime.RetainFailed; kept == errors.Is(err, os.ErrNotExist) {
				t.Fatalf("kept=%t, stat: %v", kept, err)
			}
		})
	}
}

// A command Gate reads the view, and the upstream walk passes through nodes
// that are not isolated.
// roadmap: F3.1b-AC1
func TestViewCommandGateReadsIntegratedFilesThroughAPlainNode(t *testing.T) {
	testenv.RequireExecutable(t, "/usr/bin/diff")
	src := viewRepo(t)
	name := func(file string) graph.NodeDefinition {
		return graph.NodeDefinition{Type: "shell", Config: graph.NodeConfig{"command": "/usr/bin/printf", "args": []string{file}}, Outputs: map[string]graph.PortDefinition{"stdout": {Type: graph.ValueTypeString}}}
	}
	check := graph.NodeDefinition{
		Type:    "gate",
		Config:  graph.NodeConfig{"check_id": "same", "kind": "command", "command": "/usr/bin/diff", "cwd": src, "left_input": "from_left", "right_input": "from_right", "workspace_view": "integrated"},
		Outputs: map[string]graph.PortDefinition{"verdict": {Type: graph.ValueTypeString}},
	}
	d := viewGraph(map[string]graph.NodeDefinition{
		"a":    writerNode(src, "printf 'x\\n' >a.txt; printf 'x\\n' >copy.txt"),
		"left": name("a.txt"), "right": name("copy.txt"), "gate": check,
	}, "a>left", "left>gate", "right>gate")
	// copy.txt exists only in the unit of a, and a.txt differs in the source.
	result := runView(t, d, newGitWorkspaces(t), "")
	requireSucceeded(t, result)
	if releasedOf(t, result, "gate").Reason != events.ReleaseViewCompleted {
		t.Fatalf("released %+v", releasedOf(t, result, "gate"))
	}
}

// roadmap: F3.1b-AC2
func TestConflictingWritersStopTheRunBeforeAnyView(t *testing.T) {
	src := viewRepo(t)
	d := viewGraph(map[string]graph.NodeDefinition{
		"a": writerNode(src, "printf 'one\\nA\\nthree\\n' >shared.txt"),
		"b": writerNode(src, "printf 'one\\nB\\nthree\\n' >shared.txt"),
		"n": viewShell(src, "true"),
	}, "a>n", "b>n")
	result := runView(t, d, newGitWorkspaces(t), "")
	if result.Failure == nil || result.Failure.Kind != run.FailureNeedsIntervention || result.Failure.NodeID != "b" {
		t.Fatalf("failure %+v", result.Failure)
	}
	conflicts := eventsOf(result, events.WorkspaceConflict)
	if len(conflicts) != 1 || conflicts[0].NodeID != "b" || conflicts[0].Payload.(events.WorkspaceConflictPayload).Stage != "" {
		t.Fatalf("conflicts %+v", conflicts)
	}
	if len(ofType(result.Events, events.NodeStarted, "n")) != 0 || viewRefs(t, src) != "" {
		t.Fatalf("n started or a view ref exists: %q", viewRefs(t, src))
	}
}

// chain is a -> d -> n: two isolated Agents, d with a view, and a Shell view.
func chain(src string) *graph.Definition {
	units := unitGraph(src, []string{"a", "d"}, "a", "d").Nodes
	d := units["d"]
	d.Config["workspace_view"] = "integrated"
	d.Config["allowed_paths"] = []string{"shared.txt", "d.txt"}
	units["d"] = d
	units["n"] = viewShell(src, "cat shared.txt")
	return viewGraph(units, "a>d", "d>n")
}

// roadmap: F3.1b-AC3, F3.1b-AC4, F3.1b-AC7
func TestViewChainBuildsAndIntegratesASequentialEdit(t *testing.T) {
	src := viewRepo(t)
	before := sourceFingerprint(t, src)
	var seen string
	a, _ := editAdapter(t, func(t *testing.T, in agent.AgentExecutionInput, _ int) bool {
		if in.Task == "a" {
			isoWrite(t, in.Workspace, "shared.txt", "one\nA\nthree\n")
			isoWrite(t, in.Workspace, "a.txt", "by a\n")
			return true
		}
		seen = isoRead(t, in.Workspace, "shared.txt") + isoRead(t, in.Workspace, "a.txt")
		isoWrite(t, in.Workspace, "shared.txt", "one\nD\nthree\n")
		return true
	})
	result, err := runtime.Run(context.Background(), chain(src), nil, shellRunner{agents: compose(a)}, gitOptions(newGitWorkspaces(t), ""))
	if err != nil {
		t.Fatal(err)
	}
	isolation := requireSucceeded(t, result)
	if seen != "one\nA\nthree\nby a\n" {
		t.Fatalf("d started with %q", seen)
	}
	if got := stdoutOf(t, result, "n"); got != "one\nD\nthree\n" {
		t.Fatalf("n read %q", got)
	}
	if got := isoGit(t, src, "show", isolation.IntegratedCommit+":shared.txt"); got != "one\nD\nthree" {
		t.Fatalf("integrated shared.txt = %q", got)
	}
	// The unit of d is a child of its view, so only d's own change is its own.
	view := isolation.Views[0]
	for _, unit := range isolation.Units {
		if unit.NodeID != "d" {
			continue
		}
		parent, changed := isoGit(t, src, "rev-parse", unit.Commit+"^"), isoGit(t, src, "diff", "--name-only", unit.Commit+"^", unit.Commit)
		if view.NodeID != "d" || parent != view.Commit || changed != "shared.txt" {
			t.Fatalf("the unit of d: parent %s view %+v changed %q", parent, view, changed)
		}
	}
	if after := sourceFingerprint(t, src); after != before {
		t.Fatalf("the source checkout changed:\n%s\n---\n%s", before, after)
	}
}

// roadmap: F3.1b-AC5
func TestViewExcludesAnIsolatedSiblingThatIsNotUpstream(t *testing.T) {
	src := viewRepo(t)
	d := viewGraph(map[string]graph.NodeDefinition{
		"a":       writerNode(src, "printf 'a\\n' >from-a.txt"),
		"sibling": writerNode(src, "printf 's\\n' >from-sibling.txt"),
		"n":       viewShell(src, "ls"),
	}, "a>n")
	result := runView(t, d, newGitWorkspaces(t), "")
	requireSucceeded(t, result)
	if got := stdoutOf(t, result, "n"); !strings.Contains(got, "from-a.txt") || strings.Contains(got, "from-sibling.txt") {
		t.Fatalf("the view lists %q", got)
	}
}

// roadmap: F3.1b-AC10
func TestViewTreeIsTheSameInTwentyRuns(t *testing.T) {
	src := viewRepo(t)
	trees := map[string]bool{}
	for range 20 {
		result := runView(t, twoWriters(src, "true"), newGitWorkspaces(t), runtime.RetainNever)
		trees[isoGit(t, src, "rev-parse", requireSucceeded(t, result).Views[0].Commit+"^{tree}")] = true
	}
	if len(trees) != 1 {
		t.Fatalf("%d different trees", len(trees))
	}
}

// An upstream unit can replace the directory of the view consumer with a link
// to the source checkout; the consumer then never starts there.
func TestViewConsumerNeverStartsInAReplacedDirectory(t *testing.T) {
	src := viewRepo(t)
	sub := filepath.Join(src, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	isoWrite(t, sub, "kept.txt", "kept\n")
	isoGit(t, src, "add", ".")
	isoGit(t, src, "commit", "-q", "-m", "sub")
	before := sourceFingerprint(t, src)
	d := viewGraph(map[string]graph.NodeDefinition{
		"a": writerNode(src, "rm -r sub; ln -s '"+sub+"' sub"),
		"n": viewShell(sub, "echo escaped >escaped.txt"),
	}, "a>n")
	result := runView(t, d, newGitWorkspaces(t), "")
	if result.State != run.RunFailed || result.Failure.NodeID != "n" {
		t.Fatalf("state %s failure %+v", result.State, result.Failure)
	}
	finished := ofType(result.Events, events.NodeFinished, "n")[0].Payload.(events.NodeFinishedPayload)
	if !slices.Contains(finished.DiagnosticCodes, "E_WORKSPACE_REPLACED") {
		t.Fatalf("codes %v", finished.DiagnosticCodes)
	}
	if after := sourceFingerprint(t, src); after != before {
		t.Fatalf("the source checkout changed:\n%s\n---\n%s", before, after)
	}
}

// scriptedViews replaces the view builder of a real manager.
type scriptedViews struct {
	*gitWorkspaces
	build  func(context.Context) (runtime.WorkspaceView, error)
	builds int
}

func (s *scriptedViews) BuildView(ctx context.Context, source runtime.WorkspaceSource, ref string, units []runtime.ViewUnit) (runtime.WorkspaceView, error) {
	s.builds++
	if s.build == nil {
		return s.gitWorkspaces.BuildView(ctx, source, ref, units)
	}
	return s.build(ctx)
}

// roadmap: F3.1b-AC11
func TestViewThatCannotBeBuiltNeverStartsItsNode(t *testing.T) {
	conflict := runtime.WorkspaceView{Conflict: &runtime.ViewConflict{Unit: 1, TipCommit: fakeBaseSHA, Paths: []string{"shared.txt"}}}
	for name, tc := range map[string]struct {
		build func(context.Context, context.CancelFunc) (runtime.WorkspaceView, error)
		kind  run.FailureKind
		code  string
		state run.State
	}{
		"conflict": {func(context.Context, context.CancelFunc) (runtime.WorkspaceView, error) { return conflict, nil }, run.FailureNeedsIntervention, "E_WORKSPACE_CONFLICT", run.RunFailed},
		"failure": {func(context.Context, context.CancelFunc) (runtime.WorkspaceView, error) {
			return runtime.WorkspaceView{}, errors.New("boom")
		}, run.FailureExecutor, "E_WORKSPACE_VIEW", run.RunFailed},
		"cancel": {func(ctx context.Context, cancel context.CancelFunc) (runtime.WorkspaceView, error) {
			cancel()
			return runtime.WorkspaceView{}, ctx.Err()
		}, "", "", run.RunCancelled},
	} {
		t.Run(name, func(t *testing.T) {
			src := viewRepo(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			manager := &scriptedViews{gitWorkspaces: newGitWorkspaces(t)}
			manager.build = func(c context.Context) (runtime.WorkspaceView, error) { return tc.build(c, cancel) }
			result, err := runtime.Run(ctx, twoWriters(src, "true"), nil, shellRunner{agents: compose(newLoopAdapter())}, gitOptions(manager, ""))
			if err != nil || result.State != tc.state {
				t.Fatalf("%v state %s failure %+v", err, result.State, result.Failure)
			}
			if len(ofType(result.Events, events.WorkspacePrepared, "n")) != 0 || viewRefs(t, src) != "" || len(result.Isolation.Views) != 0 {
				t.Fatal("a view was prepared or recorded")
			}
			if tc.state == run.RunCancelled {
				return
			}
			finished := ofType(result.Events, events.NodeFinished, "n")[0].Payload.(events.NodeFinishedPayload)
			if finished.FailureKind != string(tc.kind) || !slices.Contains(finished.DiagnosticCodes, tc.code) {
				t.Fatalf("finished %+v", finished)
			}
			if tc.kind != run.FailureNeedsIntervention {
				return
			}
			conflicts := ofType(result.Events, events.WorkspaceConflict, "n")
			if len(conflicts) != 1 || conflicts[0].AttemptID != "" {
				t.Fatalf("conflicts %+v", conflicts)
			}
			payload := conflicts[0].Payload.(events.WorkspaceConflictPayload)
			if payload.Stage != events.WorkspaceStageView || !strings.Contains(payload.UnitRef, "/units/b-") || !slices.Equal(payload.Paths, []string{"shared.txt"}) {
				t.Fatalf("payload %+v", payload)
			}
		})
	}
}

// roadmap: F3.1b-AC8
func TestIsolatedAgentViewIsBuiltOnceAcrossAttempts(t *testing.T) {
	src := viewRepo(t)
	d := chain(src)
	n := d.Nodes["d"]
	n.Loop.MaxAttempts = 2
	d.Nodes["d"] = n
	var second string
	a, count := editAdapter(t, func(t *testing.T, in agent.AgentExecutionInput, attempt int) bool {
		if in.Task == "a" {
			isoWrite(t, in.Workspace, "shared.txt", "one\nA\nthree\n")
			return true
		}
		if attempt == 1 {
			isoWrite(t, in.Workspace, "d.txt", "first attempt\n")
			return false
		}
		second = isoRead(t, in.Workspace, "d.txt") + isoRead(t, in.Workspace, "shared.txt")
		return true
	})
	manager := &scriptedViews{gitWorkspaces: newGitWorkspaces(t)}
	result, err := runtime.Run(context.Background(), d, nil, shellRunner{agents: compose(a)}, gitOptions(manager, ""))
	if err != nil {
		t.Fatal(err)
	}
	requireSucceeded(t, result)
	if count("d") != 2 || second != "first attempt\none\nA\nthree\n" {
		t.Fatalf("attempts %d, second saw %q", count("d"), second)
	}
	if manager.builds != 2 { // d and n, once each
		t.Fatalf("%d views built", manager.builds)
	}
}

// A run cancelled while the command runs in its view keeps that view.
// roadmap: F3.1b-AC9
func TestViewOfACancelledNodeIsKept(t *testing.T) {
	testenv.RequireExecutable(t, "/usr/bin/mkfifo")
	src := viewRepo(t)
	started := filepath.Join(t.TempDir(), "started")
	if out, err := exec.Command("/usr/bin/mkfifo", started).CombinedOutput(); err != nil {
		t.Fatalf("mkfifo: %v %s", err, out)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	go func() {
		// Opens when the command opens the other end.
		if _, err := os.ReadFile(started); err == nil {
			cancel()
		}
	}()
	result, err := runtime.Run(ctx, twoWriters(src, "echo x >'"+started+"'; exec sleep 600"), nil, shellRunner{agents: compose(newLoopAdapter())}, gitOptions(newGitWorkspaces(t), ""))
	if err != nil {
		t.Fatal(err)
	}
	released := releasedOf(t, result, "n")
	if result.State != run.RunCancelled || released.Reason != events.ReleaseCancelled || !released.View {
		t.Fatalf("state %s released %+v", result.State, released)
	}
	if _, err := os.Stat(released.Path); err != nil {
		t.Fatalf("the view of a cancelled node is gone: %v", err)
	}
}

// viewHangup hangs up while the view node n runs.
type viewHangup struct {
	shellRunner
	hangUp func()
}

func (e viewHangup) ExecuteNodeObserved(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	if id != "n" {
		return e.shellRunner.ExecuteNodeObserved(ctx, id, n, in, o)
	}
	e.hangUp()
	<-ctx.Done()
	return nil, nil, ctx.Err()
}

// A graph with views cannot be resumed, so a hangup cancels its run also when
// the run was started to be resumable.
//
// roadmap: F3.1b-AC9, F3.4-AC2
func TestViewHangupCancelsAResumableRun(t *testing.T) {
	src := viewRepo(t)
	ctx, hangUp := hangupContext(t)
	executor := viewHangup{shellRunner{agents: compose(newLoopAdapter())}, hangUp}
	s := runSuspended(t, ctx, twoWriters(src, "true"), executor, func(o *runtime.Options) {
		o.Workspaces = newGitWorkspaces(t)
	})
	if s.result.State != run.RunCancelled || s.result.Reason != run.CancelInterrupt {
		t.Fatalf("run %s (%s): %v", s.result.State, s.result.Reason, kinds(s.log.accepted))
	}
	if s.log.count(events.RunInterrupted, "") != 0 || s.log.count(events.RunFinished, "") != 1 || s.log.count(events.NodeFinished, "n") != 1 {
		t.Fatalf("%v", kinds(s.log.accepted))
	}
}
