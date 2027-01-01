package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/gate"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/shell"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// shellRunner runs real Shell and Gate nodes, as the CLI composition does, and
// Agent nodes through a fake adapter.
type shellRunner struct{ agents composition }

func (e shellRunner) ExecuteNode(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value) (map[string]graph.Value, error) {
	values, _, err := e.ExecuteNodeObserved(ctx, id, n, in, runtime.ExecutionObservation{})
	return values, err
}

func (e shellRunner) ExecuteNodeObserved(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	switch n.Type {
	case "gate":
		return (gate.Executor{}).ExecuteNodeObserved(ctx, id, n, in, o)
	case "agent":
		return e.agents.ExecuteNodeObserved(ctx, id, n, in, o)
	}
	values, err := (shell.Executor{}).Run(ctx, shell.Request{NodeID: id, Node: n, Inputs: in, Observe: o.Log, Attempt: o.AttemptNumber, Secrets: o.SecretEnv})
	return values, nil, err
}

func (shellRunner) ReceivesSecret(node graph.NodeDefinition, _ string) bool {
	return node.Type == "shell"
}

func (e shellRunner) ValidateNodeConfig(id string, n graph.NodeDefinition) error {
	if n.Type == "shell" {
		return (shell.Executor{}).ValidateNodeConfig(id, n)
	}
	return e.agents.ValidateNodeConfig(id, n)
}

func (e shellRunner) PreflightNode(ctx context.Context, id string, n graph.NodeDefinition) error {
	if n.Type == "shell" {
		return nil
	}
	return e.agents.PreflightNode(ctx, id, n)
}

// isolatedShell is an enrolled loop Shell in cwd. script must print one JSON
// object; the embedded Gate accepts {"ok":true}.
func isolatedShell(cwd, script string, attempts int) graph.NodeDefinition {
	return graph.NodeDefinition{
		Type:    "shell",
		Config:  graph.NodeConfig{"command": "/bin/sh", "args": []string{"-c", script}, "cwd": cwd, "stdout_json": true, "isolation": "worktree"},
		Outputs: map[string]graph.PortDefinition{"json": {Type: graph.ValueTypeJSON, Required: true}},
		Loop: &graph.LoopDefinition{
			MaxAttempts: attempts,
			Gate: graph.LoopGateDefinition{
				Inputs: map[string]graph.PortDefinition{"candidate": {Type: graph.ValueTypeJSON, Required: true}},
				Config: graph.NodeConfig{"check_id": "quality", "kind": "json_predicate", "input": "candidate", "field": []string{"ok"}, "operator": "eq", "expected": true},
			},
			Bindings: []graph.LoopBinding{{From: "candidate.outputs.json", To: "gate.inputs.candidate"}},
		},
	}
}

func shellUnits(nodes map[string]graph.NodeDefinition) *graph.Definition {
	d := &graph.Definition{ID: "shells", Inputs: map[string]graph.InputDefinition{}, Nodes: nodes, Edges: []graph.EdgeDefinition{}, Outputs: map[string]graph.OutputDefinition{}}
	for _, id := range []string{"a", "b", "c"} {
		if _, ok := nodes[id]; ok {
			d.Units = append(d.Units, id)
		}
	}
	return d
}

func runShells(t *testing.T, d *graph.Definition, policy runtime.RetainPolicy) run.Result {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	result, err := runtime.Run(ctx, d, nil, shellRunner{agents: compose(newLoopAdapter())}, gitOptions(newGitWorkspaces(t), policy))
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func requireSucceeded(t *testing.T, result run.Result) *run.IsolationResult {
	t.Helper()
	if result.State != run.RunSucceeded || result.Isolation == nil {
		t.Fatalf("state=%s failure=%+v isolation=%+v", result.State, result.Failure, result.Isolation)
	}
	return result.Isolation
}

const accept = `; printf '{"ok":true}'`

// rendezvous returns shell prefixes for two units that both block until the
// other one runs too, so a completed run proves the attempts overlapped.
func rendezvous(t *testing.T) (first, second string) {
	t.Helper()
	testenv.RequireExecutable(t, "/usr/bin/mkfifo")
	dir := t.TempDir()
	left, right := filepath.Join(dir, "left"), filepath.Join(dir, "right")
	if out, err := exec.Command("/usr/bin/mkfifo", left, right).CombinedOutput(); err != nil {
		t.Fatalf("mkfifo: %v %s", err, out)
	}
	return fmt.Sprintf("echo x >'%s'; read _ <'%s'; ", left, right), fmt.Sprintf("read _ <'%s'; echo x >'%s'; ", left, right)
}

// roadmap: F3.1c-AC3, F3.1c-AC6, F3.1c-AC11
func TestShellIsolationParallelProducersWriteTheSameFileWithoutARace(t *testing.T) {
	for _, tc := range []struct {
		name, a, b, merged string
		files              []string // written in this order; b.txt sorts first
		conflict           bool
	}{
		{name: "clean merge", files: []string{"shared.txt"}, a: `one-A\ntwo\nthree\n`, b: `one\ntwo\nthree-B\n`, conflict: false, merged: "one-A\ntwo\nthree-B"},
		{name: "conflict", files: []string{"shared.txt", "b.txt"}, a: `one\nA\nthree\n`, b: `one\nB\nthree\n`, conflict: true, merged: "one\nA\nthree"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := shellRepo(t)
			before := sourceFingerprint(t, src)
			meetA, meetB := rendezvous(t)
			write := func(content string) string {
				// The content is read back after both units wrote it.
				return fmt.Sprintf(`for f in %s; do printf '%s' >"$f"; done; `, strings.Join(tc.files, " "), content)
			}
			verify := func(content string) string {
				return fmt.Sprintf(`for f in %s; do test "$(cat "$f")" = "$(printf '%s')" || exit 9; done`, strings.Join(tc.files, " "), content)
			}
			d := shellUnits(map[string]graph.NodeDefinition{
				"a": isolatedShell(src, write(tc.a)+meetA+verify(tc.a)+accept, 1),
				"b": isolatedShell(src, write(tc.b)+meetB+verify(tc.b)+accept, 1),
			})
			result := runShells(t, d, "")
			if after := sourceFingerprint(t, src); after != before {
				t.Fatalf("the source checkout changed:\n%s\n---\n%s", before, after)
			}
			requireMergeOutcome(t, result, tc.conflict)
			for _, file := range tc.files {
				if got := isoGit(t, src, "show", result.Isolation.IntegratedCommit+":"+file); got != tc.merged {
					t.Fatalf("integrated %s = %q, want %q", file, got, tc.merged)
				}
			}
		})
	}
}

func requireMergeOutcome(t *testing.T, result run.Result, conflict bool) {
	t.Helper()
	conflicts := eventsOf(result, events.WorkspaceConflict)
	if !conflict {
		requireSucceeded(t, result)
		if len(conflicts) != 0 {
			t.Fatalf("unexpected conflicts %+v", conflicts)
		}
		return
	}
	if result.Failure == nil || result.Failure.Kind != run.FailureNeedsIntervention || result.Failure.NodeID != "b" || len(conflicts) != 1 {
		t.Fatalf("failure=%+v conflicts=%d", result.Failure, len(conflicts))
	}
	if paths := conflicts[0].Payload.(events.WorkspaceConflictPayload).Paths; fmt.Sprint(paths) != "[b.txt shared.txt]" {
		t.Fatalf("conflict paths %v, want them sorted", paths)
	}
	if retained := result.Isolation.Retained; len(retained) != 1 || retained[0].NodeID != "b" || retained[0].Reason != "conflict" {
		t.Fatalf("retained %+v", retained)
	}
}

// roadmap: F3.1c-AC4, F3.1c-AC6
func TestShellIsolationRejectedAttemptNeverLeavesItsWorktree(t *testing.T) {
	src := shellRepo(t)
	before := sourceFingerprint(t, src)
	d := shellUnits(map[string]graph.NodeDefinition{
		"a": isolatedShell(src, `echo accepted >accepted.txt`+accept, 1),
		"b": isolatedShell(src, `echo rejected >rejected.txt; echo rejected >a.txt; printf '{"ok":false}'`, 2),
	})
	result := runShells(t, d, "")
	if result.Failure == nil || result.Failure.Kind != run.FailureNeedsIntervention || result.Failure.NodeID != "b" {
		t.Fatalf("failure %+v", result.Failure)
	}
	if after := sourceFingerprint(t, src); after != before {
		t.Fatalf("the source checkout changed:\n%s\n---\n%s", before, after)
	}
	if _, err := os.Stat(filepath.Join(src, "rejected.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("rejected.txt reached the source checkout: %v", err)
	}
	tree := isoGit(t, src, "ls-tree", "-r", "--name-only", result.Isolation.IntegratedRef)
	if !strings.Contains(tree, "accepted.txt") || strings.Contains(tree, "rejected.txt") {
		t.Fatalf("integrated tree:\n%s", tree)
	}
	if got := isoGit(t, src, "show", result.Isolation.IntegratedRef+":a.txt"); got != "a" {
		t.Fatalf("a rejected edit reached the integrated ref: %q", got)
	}
}

// roadmap: F3.1c-AC7
func TestShellIsolationRetriesInTheSameWorktree(t *testing.T) {
	src := shellRepo(t)
	script := `pwd -P >>dirs.txt
if [ "$TARMIND_ATTEMPT" = 1 ]; then echo draft >draft.txt; printf '{"ok":false}'; exit; fi
rm draft.txt || exit 9
echo final >result.txt` + accept
	result := runShells(t, shellUnits(map[string]graph.NodeDefinition{"a": isolatedShell(src, script, 3)}), "")
	iso := requireSucceeded(t, result)
	dirs := strings.Split(isoGit(t, src, "show", iso.IntegratedRef+":dirs.txt"), "\n")
	prepared := eventsOf(result, events.WorkspacePrepared)
	if len(prepared) != 1 || len(dirs) != 2 || dirs[0] != dirs[1] || dirs[0] != prepared[0].Payload.(events.WorkspacePreparedPayload).Path {
		t.Fatalf("attempts ran in %v, prepared %d worktrees", dirs, len(prepared))
	}
	if tree := isoGit(t, src, "ls-tree", "-r", "--name-only", iso.IntegratedRef); strings.Contains(tree, "draft.txt") || !strings.Contains(tree, "result.txt") {
		t.Fatalf("integrated tree:\n%s", tree)
	}
	if got := len(eventsOf(result, events.ReturnEnvelope)); got != 2 {
		t.Fatalf("%d return envelopes, want one per checked attempt", got)
	}
}

// sourceWithDirectory adds a tracked sub/dir and a tracked symlink "alias" that
// names it by its absolute path in the source checkout.
func sourceWithDirectory(t *testing.T) string {
	t.Helper()
	src := shellRepo(t)
	if err := os.MkdirAll(filepath.Join(src, "sub", "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	isoWrite(t, filepath.Join(src, "sub", "dir"), "keep.txt", "keep\n")
	if err := os.Symlink(filepath.Join(src, "sub", "dir"), filepath.Join(src, "alias")); err != nil {
		t.Fatal(err)
	}
	isoGit(t, src, "add", ".")
	isoGit(t, src, "commit", "-q", "-m", "directories")
	return src
}

// withTestCommand replaces the Gate with a test_command run in cwd.
func withTestCommand(n graph.NodeDefinition, cwd, script string) graph.NodeDefinition {
	n.Loop.Gate.Config = graph.NodeConfig{"check_id": "tests", "kind": "test_command", "input": "candidate", "command": "/bin/sh", "args": []string{"-c", script}, "cwd": cwd, "side_effects": "none"}
	return n
}

// The cwd and the Gate's cwd both go through a tracked symlink that points at
// the source checkout by absolute path: neither may end up there.
//
// roadmap: F3.1c-AC5, F3.1c-AC8
func TestShellIsolationMapsProducerAndGateDirectoriesIntoTheWorktree(t *testing.T) {
	for _, name := range []string{filepath.Join("sub", "dir"), "alias"} {
		t.Run(name, func(t *testing.T) {
			src := sourceWithDirectory(t)
			before := sourceFingerprint(t, src)
			cwd := filepath.Join(src, name)
			node := withTestCommand(isolatedShell(cwd, `pwd -P >where.txt`+accept, 1), cwd, `test "$(cat where.txt)" = "$(pwd -P)"`)
			result := runShells(t, shellUnits(map[string]graph.NodeDefinition{"a": node}), "")
			iso := requireSucceeded(t, result)
			path := firstEvent(t, result, events.WorkspacePrepared).Payload.(events.WorkspacePreparedPayload).Path
			if got := isoGit(t, src, "show", iso.IntegratedRef+":sub/dir/where.txt"); got != filepath.Join(path, "sub", "dir") {
				t.Fatalf("the command ran in %q, want sub/dir of %q", got, path)
			}
			if after := sourceFingerprint(t, src); after != before {
				t.Fatalf("the source checkout changed:\n%s\n---\n%s", before, after)
			}
		})
	}
}

// requireShellPreflightFailure asserts a PreflightError that names node a and
// mentions text, with no event and no worktree root.
func requireShellPreflightFailure(t *testing.T, d *graph.Definition, workspaces runtime.WorkspaceManager, mention string) {
	t.Helper()
	result, err := runtime.Run(context.Background(), d, nil, shellRunner{agents: compose(newLoopAdapter())}, gitOptions(workspaces, ""))
	var preflight *run.PreflightError
	if !errors.As(err, &preflight) || len(result.Events) != 0 {
		t.Fatalf("want a PreflightError without events, got %v (%d events)", err, len(result.Events))
	}
	diagnostic := preflight.Diagnostics.Diagnostics[0]
	if diagnostic.Location.NodeID != "a" || !strings.Contains(diagnostic.Message, `"a"`) || !strings.Contains(diagnostic.Message, mention) {
		t.Fatalf("diagnostic %+v does not name node a and mention %q", diagnostic, mention)
	}
}

// roadmap: F3.1c-AC2
func TestShellIsolationRequiresAnEnrolledLoop(t *testing.T) {
	src := isoRepo(t)
	t.Run("standalone", func(t *testing.T) {
		n := isolatedShell(src, "true", 1)
		n.Loop = nil
		d := shellUnits(map[string]graph.NodeDefinition{"a": n})
		d.Units = nil
		requireShellPreflightFailure(t, d, newGitWorkspaces(t), "listed in units")
	})
	t.Run("loop not in units", func(t *testing.T) {
		d := shellUnits(map[string]graph.NodeDefinition{"a": isolatedShell(src, "true", 1)})
		d.Units = nil
		requireShellPreflightFailure(t, d, newGitWorkspaces(t), "listed in units")
	})
	t.Run("invalid value", func(t *testing.T) {
		n := isolatedShell(src, "true", 1)
		n.Config["isolation"] = "container"
		requireShellPreflightFailure(t, shellUnits(map[string]graph.NodeDefinition{"a": n}), newGitWorkspaces(t), "isolation must be")
	})
	t.Run("manager without directory support", func(t *testing.T) {
		d := shellUnits(map[string]graph.NodeDefinition{"a": isolatedShell(src, "true", 1)})
		requireShellPreflightFailure(t, d, &fakeWorkspaces{}, "cannot isolate Shell")
	})
}

// roadmap: F3.1c-AC5
func TestShellIsolationRefusesDirectoriesItCannotMap(t *testing.T) {
	src := sourceWithDirectory(t)
	if err := os.Mkdir(filepath.Join(src, "untracked"), 0o755); err != nil {
		t.Fatal(err)
	}
	other := shellRepo(t)
	shellIn := func(cwd string) *graph.Definition {
		return shellUnits(map[string]graph.NodeDefinition{"a": isolatedShell(cwd, "true", 1)})
	}
	for _, tc := range []struct {
		name    string
		d       *graph.Definition
		mention string
	}{
		{"outside any repository", shellIn(t.TempDir()), "not inside a non-bare Git worktree"},
		{"missing", shellIn(filepath.Join(src, "none")), "not an existing directory"},
		{"untracked", shellIn(filepath.Join(src, "untracked")), "not part of the base commit"},
		{"Gate outside", shellUnits(map[string]graph.NodeDefinition{"a": withTestCommand(isolatedShell(src, "true", 1), other, "true")}), "loop.gate.config.cwd"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireShellPreflightFailure(t, tc.d, newGitWorkspaces(t), tc.mention)
			if tc.name != "outside any repository" {
				requireDirectorySuggestion(t, tc.d)
			}
		})
	}
}

func TestShellIsolationSharesOneSourceWithIsolatedAgents(t *testing.T) {
	src := sourceWithDirectory(t)
	mixed := func(agentSource string) *graph.Definition {
		d := unitGraph(agentSource, []string{"b"}, "b")
		d.Nodes["a"] = isolatedShell(filepath.Join(src, "sub", "dir"), `echo shell >a.txt`+accept, 1)
		d.Units = []string{"a", "b"}
		return d
	}
	edits, _ := editAdapter(t, func(t *testing.T, in agent.AgentExecutionInput, _ int) bool {
		isoWrite(t, in.Workspace, "b.txt", "agent\n")
		return true
	})
	result, err := runtime.Run(context.Background(), mixed(src), nil, shellRunner{agents: compose(edits)}, gitOptions(newGitWorkspaces(t), ""))
	if err != nil {
		t.Fatal(err)
	}
	iso := requireSucceeded(t, result)
	for path, want := range map[string]string{"sub/dir/a.txt": "shell", "b.txt": "agent"} {
		if got := isoGit(t, src, "show", iso.IntegratedRef+":"+path); got != want {
			t.Fatalf("integrated %s = %q, want %q", path, got, want)
		}
	}
	_, err = runtime.Run(context.Background(), mixed(shellRepo(t)), nil, shellRunner{agents: compose(edits)}, gitOptions(newGitWorkspaces(t), ""))
	if err == nil || !strings.Contains(err.Error(), "share one source") {
		t.Fatalf("two source repositories: %v", err)
	}
}

// A worktree is not a sandbox. The only Git evidence of an escape is the source
// guard; a write outside every repository leaves none.
//
// roadmap: F3.1c-AC9
func TestShellIsolationIsNotASandbox(t *testing.T) {
	for _, tc := range []struct {
		name     string
		inSource bool
	}{{"into the source checkout", true}, {"outside the repository", false}} {
		t.Run(tc.name, func(t *testing.T) {
			src := shellRepo(t)
			target := filepath.Join(t.TempDir(), "escaped.txt")
			if tc.inSource {
				target = filepath.Join(src, "escaped.txt")
			}
			result := runShells(t, shellUnits(map[string]graph.NodeDefinition{"a": isolatedShell(src, `echo out >'`+target+`'`+accept, 1)}), "")
			requireSucceeded(t, result)
			if _, err := os.Stat(target); err != nil {
				t.Fatalf("the absolute-path write was expected to escape: %v", err)
			}
			reported := eventsOf(result, events.SourceWorkspaceChanged)
			if !tc.inSource {
				if len(reported) != 0 {
					t.Fatalf("no Git evidence exists outside the repository, got %+v", reported)
				}
				return
			}
			if len(reported) != 1 || fmt.Sprint(reported[0].Payload.(events.SourceWorkspaceChangedPayload).Paths) != "[escaped.txt]" {
				t.Fatalf("source guard reported %+v", reported)
			}
		})
	}
}

// An enrolled loop Shell without isolation keeps the shared checkout and gets
// the F1.7 envelope and accepted-value provenance.
func TestShellUnitWithoutIsolationSharesTheCheckout(t *testing.T) {
	src := shellRepo(t)
	n := isolatedShell(src, `echo shared >made.txt`+accept, 1)
	delete(n.Config, "isolation")
	result := runShells(t, shellUnits(map[string]graph.NodeDefinition{"a": n}), "")
	if result.State != run.RunSucceeded || result.Isolation != nil || len(eventsOf(result, events.WorkspacePrepared)) != 0 {
		t.Fatalf("state=%s isolation=%+v", result.State, result.Isolation)
	}
	if got := isoRead(t, src, "made.txt"); got != "shared\n" {
		t.Fatalf("made.txt = %q", got)
	}
	envelopes := eventsOf(result, events.ReturnEnvelope)
	if len(envelopes) != 1 || len(envelopes[0].Payload.(events.ReturnEnvelopePayload).IntendedScope) != 0 {
		t.Fatalf("envelopes %+v", envelopes)
	}
	if node := nodeResult(result, "a"); node.AcceptedAttemptID == "" || node.Outputs[0].Provenance == nil {
		t.Fatalf("accepted value has no provenance: %+v", node)
	}
}

// Non-ignored files are integrated wherever they are in the worktree, so the
// F3.8 scan covers all of it even when the Shell runs in a subdirectory.
func TestShellIsolationScansTheWholeWorktreeForGrantedSecrets(t *testing.T) {
	src := sourceWithDirectory(t)
	d := shellUnits(map[string]graph.NodeDefinition{"a": isolatedShell(filepath.Join(src, "sub", "dir"), "true"+accept, 1)})
	d.Secrets = map[string]graph.SecretDefinition{"gh_token": {SecretRef: "env/GITHUB_TOKEN"}}
	d.Nodes["a"].Config["secret_env"] = map[string]any{"GH_TOKEN": "gh_token"}
	var sink []events.Event
	options := deliveryOptions(tokenResolver{}, &sink)
	scanner := &fakeScanner{}
	options.WorkspaceScanner, options.Workspaces = scanner, newGitWorkspaces(t)
	result, err := runtime.Run(context.Background(), d, nil, shellRunner{agents: compose(newLoopAdapter())}, options)
	if err != nil {
		t.Fatal(err)
	}
	requireSucceeded(t, result)
	path := firstEvent(t, result, events.WorkspacePrepared).Payload.(events.WorkspacePreparedPayload).Path
	if fmt.Sprint(scanner.beginRoots) != fmt.Sprint([]string{path}) {
		t.Fatalf("scanned %v, want the worktree root %s", scanner.beginRoots, path)
	}
}
