package runtime_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// serviceRepo is a committed repository with service/f and tracked symlinks to
// that directory in every form a Gate directory can be written in (#404).
func serviceRepo(t *testing.T) string {
	t.Helper()
	src := isoRepo(t)
	// Git for Windows turns links off in a new repository; isolation refuses that.
	isoGit(t, src, "config", "--local", "core.symlinks", "true")
	service := filepath.Join(src, "service")
	for _, dir := range []string{service, filepath.Join(src, "links")} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	isoWrite(t, service, "f", "base\n")
	for name, target := range map[string]string{
		"absolute":       service,
		"relative":       "service",
		"chain":          "absolute",
		"links/absolute": service,
		"self":           src,
		"outside":        filepath.Dir(src),
		"dangling":       filepath.Join(src, "nowhere"),
	} {
		if err := os.Symlink(target, filepath.Join(src, name)); err != nil {
			t.Fatal(err)
		}
	}
	isoGit(t, src, "add", ".")
	isoGit(t, src, "commit", "-q", "-m", "service and links")
	return src
}

// testCommandAgent is one isolated Agent, node a, whose embedded Gate runs
// script in cwd.
func testCommandAgent(source, cwd, script string) *graph.Definition {
	d := unitGraph(source, []string{"a"}, "a")
	d.Nodes["a"] = withTestCommand(d.Nodes["a"], cwd, script)
	return d
}

// serviceEditor is an Agent that writes content to service/f in its worktree.
func serviceEditor(t *testing.T, content string) *loopAdapter {
	t.Helper()
	a, _ := editAdapter(t, func(t *testing.T, in agent.AgentExecutionInput, _ int) bool {
		isoWrite(t, filepath.Join(in.Workspace, "service"), "f", content)
		return true
	})
	return a
}

func runAgents(t *testing.T, d *graph.Definition, e runtime.Executor) run.Result {
	t.Helper()
	result, err := runtime.Run(context.Background(), d, nil, e, gitOptions(newGitWorkspaces(t), ""))
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func preparedPath(t *testing.T, result run.Result) string {
	t.Helper()
	prepared := eventsOf(result, events.WorkspacePrepared)
	if len(prepared) != 1 {
		t.Fatalf("%d prepared worktrees, want one", len(prepared))
	}
	return prepared[0].Payload.(events.WorkspacePreparedPayload).Path
}

func onlyCheck(t *testing.T, result run.Result) events.CheckResult {
	t.Helper()
	checks := eventsOf(result, events.GateCheck)
	if len(checks) != 1 {
		t.Fatalf("%d Gate checks, want one; failure %+v", len(checks), result.Failure)
	}
	return checks[0].Payload.(events.CheckResult)
}

// The Agent changes service/f only in its worktree. However the Gate names that
// directory, it must run in the worktree's copy and see the change.
func TestIsolatedAgentGateSeesTheCandidateThroughSymlinks(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	for _, name := range []string{"service", "absolute", "relative", "chain", "links/absolute", "self/service"} {
		for _, parent := range []string{"canonical root", "symlinked parent"} {
			t.Run(name+" from the "+parent, func(t *testing.T) {
				src := serviceRepo(t)
				before := sourceFingerprint(t, src)
				root := src
				if parent == "symlinked parent" {
					root = filepath.Join(t.TempDir(), "alias")
					if err := os.Symlink(src, root); err != nil {
						t.Fatal(err)
					}
				}
				d := testCommandAgent(root, filepath.Join(root, name), `pwd -P; test "$(cat f)" = changed`)
				result := runAgents(t, d, compose(serviceEditor(t, "changed\n")))
				want := filepath.Join(preparedPath(t, result), "service")
				if got := strings.TrimSpace(string(onlyCheck(t, result).Evidence[0].Stdout)); got != want {
					t.Fatalf("the Gate ran in %q, want %q", got, want)
				}
				requireSucceeded(t, result)
				if after := sourceFingerprint(t, src); after != before {
					t.Fatalf("the source checkout changed:\n%s\n---\n%s", before, after)
				}
			})
		}
	}
}

// The other direction of #404: the source still passes the check, so a Gate
// that ran there would accept a bad candidate.
func TestIsolatedAgentGateRejectsABadCandidateThroughASymlink(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	src := serviceRepo(t)
	d := testCommandAgent(src, filepath.Join(src, "absolute"), `test "$(cat f)" = base`)
	result := runAgents(t, d, compose(serviceEditor(t, "broken\n")))
	if check := onlyCheck(t, result); check.Verdict != events.CheckRed {
		t.Fatalf("verdict %s, want red", check.Verdict)
	}
	if result.Failure == nil || result.Failure.Kind != run.FailureNeedsIntervention {
		t.Fatalf("failure %+v", result.Failure)
	}
}

// A command Gate refuses a cwd with a symlink in it, so it needs the resolved
// directory; the compared file exists only in the worktree.
func TestIsolatedAgentCommandGateComparesFilesThroughASymlink(t *testing.T) {
	src := serviceRepo(t)
	d := unitGraph(src, []string{"a"}, "a")
	n := d.Nodes["a"]
	n.Outputs = map[string]graph.PortDefinition{"summary": {Type: graph.ValueTypeString, Required: true}}
	n.Loop.Gate = graph.LoopGateDefinition{
		Inputs: map[string]graph.PortDefinition{"left": {Type: graph.ValueTypeString, Required: true}, "right": {Type: graph.ValueTypeString, Required: true}},
		Config: graph.NodeConfig{"check_id": "same", "kind": "command", "command": "/usr/bin/diff", "cwd": filepath.Join(src, "absolute"), "left_input": "left", "right_input": "right"},
	}
	n.Loop.Bindings = []graph.LoopBinding{{From: "candidate.outputs.summary", To: "gate.inputs.left"}, {From: "candidate.outputs.summary", To: "gate.inputs.right"}}
	d.Nodes["a"] = n
	a := newLoopAdapter()
	a.produce = func(_ context.Context, in agent.AgentExecutionInput, _ int) (agent.AgentExecutionOutput, error) {
		isoWrite(t, filepath.Join(in.Workspace, "service"), "new", "made by the Agent\n")
		return agent.AgentExecutionOutput{Summary: "new"}, nil
	}
	requireSucceeded(t, runAgents(t, d, compose(a)))
}

// The Agent and its changed-files Gate name the repository through a tracked
// link to its own root; both must observe the worktree.
func TestIsolatedAgentScopeGateObservesTheWorktreeThroughASymlinkToTheRoot(t *testing.T) {
	src := serviceRepo(t)
	self := filepath.Join(src, "self")
	d := unitGraph(self, []string{"a"}, "a")
	n := d.Nodes["a"]
	n.Config["allowed_paths"] = []string{"service/"}
	n.Loop.Gate.Config = graph.NodeConfig{"check_id": "scope", "kind": "changed_files_scope", "input": "candidate", "mode": "deny", "workspace": self, "allowed_paths": []string{"service/"}}
	requireSucceeded(t, runAgents(t, d, compose(serviceEditor(t, "changed\n"))))
}

// Every tier of a ladder is checked in the same mapped directory.
func TestIsolatedAgentGateSeesTheCandidateOnEveryTier(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	src := serviceRepo(t)
	d := testCommandAgent(src, filepath.Join(src, "absolute"), `pwd -P; test "$(cat f)" = strong`)
	n := d.Nodes["a"]
	delete(n.Config, "adapter")
	n.Loop.MaxAttempts = 2
	n.Loop.Tiers = []graph.LoopTier{{Adapter: "cheap", Attempts: 1}, {Adapter: "strong", Attempts: 1}}
	l := newLadder()
	l.cheap.produce = serviceEditor(t, "cheap\n").produce
	l.strong.produce = serviceEditor(t, "strong\n").produce
	result := runAgents(t, d, l.executor)
	requireSucceeded(t, result)
	want := filepath.Join(preparedPath(t, result), "service")
	checks := eventsOf(result, events.GateCheck)
	if len(checks) != 2 {
		t.Fatalf("%d Gate checks, want one per tier", len(checks))
	}
	for i, e := range checks {
		if got := strings.TrimSpace(string(e.Payload.(events.CheckResult).Evidence[0].Stdout)); got != want {
			t.Fatalf("tier %d was checked in %q, want %q", i+1, got, want)
		}
	}
}

// A Gate directory that a fresh worktree would not hold as a real directory is
// refused before run_started, naming the node and the key.
func TestIsolatedAgentGateDirectoriesThatCannotBeMappedAreRefused(t *testing.T) {
	src := serviceRepo(t)
	if err := os.Mkdir(filepath.Join(src, "untracked"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, cwd, reason string }{
		{"another repository", isoRepo(t), "outside the source repository"},
		{"the parent directory", filepath.Dir(src), "outside the source repository"},
		{"a sibling that shares the root prefix", siblingOf(t, src), "outside the source repository"},
		{"a link to outside", filepath.Join(src, "outside"), "outside the source repository"},
		{"a dangling link", filepath.Join(src, "dangling"), "does not exist"},
		{"a missing directory", filepath.Join(src, "none"), "must exist in the base commit"},
		{"an untracked directory", filepath.Join(src, "untracked"), "not part of the base commit"},
		{"a file", filepath.Join(src, "a.txt"), "not part of the base commit"},
		{"Git metadata", filepath.Join(src, ".git"), "not part of the base commit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := testCommandAgent(src, tc.cwd, "true")
			mention := "loop.gate.config.cwd cannot be mapped into an isolated worktree: worktree: the directory "
			requireShellPreflightFailure(t, d, newGitWorkspaces(t), mention)
			requireShellPreflightFailure(t, d, newGitWorkspaces(t), tc.reason)
			requireDirectorySuggestion(t, d)
		})
	}
}

// requireDirectorySuggestion proves that a refused directory is answered with
// how to choose another one, not with the conditions for using isolation.
func requireDirectorySuggestion(t *testing.T, d *graph.Definition) {
	t.Helper()
	got := preflightSuggestion(t, d, newGitWorkspaces(t))
	if !strings.Contains(got, "in the base commit: commit a file in it, or point the key at a parent directory") || strings.Contains(got, "units") {
		t.Fatalf("suggestion %q does not say how to choose a directory", got)
	}
}

func preflightSuggestion(t *testing.T, d *graph.Definition, workspaces runtime.WorkspaceManager) string {
	t.Helper()
	_, err := runtime.Run(context.Background(), d, nil, shellRunner{agents: compose(newLoopAdapter())}, gitOptions(workspaces, ""))
	var preflight *run.PreflightError
	if !errors.As(err, &preflight) {
		t.Fatalf("want a PreflightError, got %v", err)
	}
	return preflight.Diagnostics.Diagnostics[0].Suggestion
}

func TestIsolationFailuresNotAboutADirectoryKeepTheGeneralSuggestion(t *testing.T) {
	notEnrolled := testCommandAgent(isoRepo(t), t.TempDir(), "true")
	notEnrolled.Units = nil
	for name, tc := range map[string]struct {
		d          *graph.Definition
		workspaces runtime.WorkspaceManager
	}{
		"not in units":                      {notEnrolled, newGitWorkspaces(t)},
		"manager without directory support": {testCommandAgent(t.TempDir(), t.TempDir(), "true"), &fakeWorkspaces{}},
		"cwd in no repository":              {shellUnits(map[string]graph.NodeDefinition{"a": isolatedShell(t.TempDir(), "true", 1)}), newGitWorkspaces(t)},
	} {
		t.Run(name, func(t *testing.T) {
			if got := preflightSuggestion(t, tc.d, tc.workspaces); !strings.Contains(got, "listed in units, in a clean Git repository") {
				t.Fatalf("suggestion %q", got)
			}
		})
	}
}

// Both remedies of the suggestion, for a package the Agent creates: the check
// is red, not an operational error, until the package is there, and then green.
func TestIsolatedAgentGateReachesADirectoryTheAgentCreates(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	for name, tc := range map[string]struct {
		committed   bool
		cwd, script string
	}{
		"from a committed parent": {false, "", `cd newpkg && pwd -P && test "$(cat f)" = made`},
		"committed beforehand":    {true, "newpkg", `pwd -P; test "$(cat f)" = made`},
	} {
		t.Run(name, func(t *testing.T) {
			src := isoRepo(t)
			if tc.committed {
				if err := os.Mkdir(filepath.Join(src, "newpkg"), 0o755); err != nil {
					t.Fatal(err)
				}
				isoWrite(t, filepath.Join(src, "newpkg"), ".gitkeep", "")
				isoGit(t, src, "add", ".")
				isoGit(t, src, "commit", "-q", "-m", "newpkg")
			}
			d := testCommandAgent(src, filepath.Join(src, tc.cwd), tc.script)
			d.Nodes["a"].Loop.MaxAttempts = 2
			creator, _ := editAdapter(t, func(t *testing.T, in agent.AgentExecutionInput, attempt int) bool {
				if attempt == 1 {
					return true
				}
				if err := os.MkdirAll(filepath.Join(in.Workspace, "newpkg"), 0o755); err != nil {
					t.Error(err)
				}
				isoWrite(t, filepath.Join(in.Workspace, "newpkg"), "f", "made\n")
				return true
			})
			result := runAgents(t, d, compose(creator))
			requireSucceeded(t, result)
			checks := eventsOf(result, events.GateCheck)
			if len(checks) != 2 || checks[0].Payload.(events.CheckResult).Verdict != events.CheckRed {
				t.Fatalf("want a red check and then a green one, got %+v", checks)
			}
			got := strings.TrimSpace(string(checks[1].Payload.(events.CheckResult).Evidence[0].Stdout))
			if want := filepath.Join(preparedPath(t, result), "newpkg"); got != want {
				t.Fatalf("the check ran in %q, want %q", got, want)
			}
		})
	}
}

// A Gate cwd that is not absolute and clean is refused by the Gate's own
// validation, with or without isolation, so it is never resolved.
func TestIsolatedAgentGateDirectoryMustBeAbsoluteAndClean(t *testing.T) {
	src := serviceRepo(t)
	for _, cwd := range []string{"service", src + "/absolute/../service", src + "/service/"} {
		requirePreflightFailure(t, testCommandAgent(src, cwd, "true"), gitOptions(newGitWorkspaces(t), ""), "canonical absolute cwd")
	}
}

func siblingOf(t *testing.T, root string) string {
	t.Helper()
	sibling := root + "2"
	if err := os.Mkdir(sibling, 0o755); err != nil {
		t.Fatal(err)
	}
	return sibling
}

// Only a Gate that names a directory needs the manager's directory support.
func TestIsolatedAgentGateDirectoryNeedsDirectorySupport(t *testing.T) {
	src := t.TempDir()
	requireShellPreflightFailure(t, testCommandAgent(src, src, "true"), &fakeWorkspaces{}, "loop.gate.config.cwd")
	result, err := runtime.Run(context.Background(), unitGraph(src, []string{"a"}, "a"), nil, compose(okAdapter()), isolationOptions(&fakeWorkspaces{root: t.TempDir()}))
	if err != nil {
		t.Fatal(err)
	}
	if result.State != run.RunSucceeded {
		t.Fatalf("a Gate without a directory: %+v", result.Failure)
	}
}
