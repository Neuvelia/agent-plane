package runtime_test

import (
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// The confinement of an isolated Agent without a POSIX shell, so that it is
// proven on every system. The scripted forms are in isolation_replaced_test.go.

// linkDirectory puts a link to the directory target at link: a junction on
// Windows, which needs no privilege (ADR-0082 section 2), a symlink elsewhere.
// It reports with Errorf because an adapter calls it from a worker goroutine.
func linkDirectory(t *testing.T, target, link string) {
	t.Helper()
	if goruntime.GOOS != "windows" {
		if err := os.Symlink(target, link); err != nil {
			t.Errorf("linking: %v", err)
		}
		return
	}
	if out, err := exec.Command("cmd", "/d", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Errorf("mklink: %v: %s", err, out)
	}
}

// replaceWithLink moves dir aside, deleting nothing, and puts a link to target
// in its place.
func replaceWithLink(t *testing.T, dir, target string) {
	t.Helper()
	if err := os.Rename(dir, dir+".moved"); err != nil {
		t.Errorf("moving the original aside: %v", err)
		return
	}
	linkDirectory(t, target, dir)
}

// existsCheck makes the Gate of n a test command that passes when name exists
// in the directory the command is started in, cwd.
func existsCheck(n graph.NodeDefinition, cwd, name string) graph.NodeDefinition {
	n = withTestCommand(n, cwd, "test -f "+name)
	if goruntime.GOOS == "windows" {
		n.Loop.Gate.Config["command"] = "cmd.exe"
		n.Loop.Gate.Config["args"] = []string{"/d", "/c", "if exist " + name + " (exit 0) else (exit 1)"}
	}
	return n
}

// An Agent that puts a link to the source checkout in the way ends its node
// before the Gate, which would pass there, and before anything is staged or
// deleted through the link, whatever the cleanup policy is.
//
// roadmap: F3.1-AC2
func TestIsolationRefusesADirectoryReplacedByALink(t *testing.T) {
	sub := filepath.Join("sub", "dir")
	for kind, tc := range map[string]struct {
		key     string
		replace func(t *testing.T, src, worktree string)
	}{
		"directory": {"loop.gate.config.cwd", func(t *testing.T, src, worktree string) {
			replaceWithLink(t, filepath.Join(worktree, sub), filepath.Join(src, sub))
		}},
		"parent": {"loop.gate.config.cwd", func(t *testing.T, src, worktree string) {
			replaceWithLink(t, filepath.Join(worktree, "sub"), filepath.Join(src, "sub"))
		}},
		"root": {"config.workspace", func(t *testing.T, src, worktree string) {
			replaceWithLink(t, worktree, src)
		}},
		"git file": {"config.workspace", func(t *testing.T, src, worktree string) {
			isoWrite(t, worktree, ".git", "gitdir: "+filepath.ToSlash(src)+"/.git\n")
		}},
	} {
		for _, policy := range []runtime.RetainPolicy{runtime.RetainFailed, runtime.RetainNever} {
			t.Run(kind+" with policy "+string(policy), func(t *testing.T) {
				src := addPrecious(t, isoRepo(t))
				before := sourceFingerprint(t, src)
				d := unitGraph(src, []string{"a"}, "a")
				d.Nodes["a"] = existsCheck(d.Nodes["a"], filepath.Join(src, sub), filepath.Join("precious", "f"))
				d.Nodes["a"].Loop.MaxAttempts = 2
				adapter, _ := editAdapter(t, func(t *testing.T, in agent.AgentExecutionInput, _ int) bool {
					tc.replace(t, src, in.Workspace)
					return true
				})
				result := runWith(t, d, compose(adapter), gitOptions(newGitWorkspaces(t), policy))
				requireReplacedFailure(t, result, tc.key, 1)
				if checks := eventsOf(result, events.GateCheck); len(checks) != 0 {
					t.Fatalf("%d checks of a replaced directory", len(checks))
				}
				if refs := isoGit(t, src, "for-each-ref", "refs/tarmind"); refs != "" {
					t.Fatalf("refs %s", refs)
				}
				requireSourceUntouched(t, src, before, result)
			})
		}
	}
}

// The embedded Gate of an isolated Agent runs in the worktree's copy of its
// directory: it sees what the Agent made there and nothing that only the source
// checkout holds.
//
// roadmap: F3.1-AC2
func TestIsolationGateSeesTheWorktreeAndNotTheSource(t *testing.T) {
	for name, want := range map[string]events.CheckVerdict{"made.txt": events.CheckGreen, "source.txt": events.CheckRed} {
		t.Run(name, func(t *testing.T) {
			src := addPrecious(t, isoRepo(t))
			cwd := filepath.Join(src, "sub", "dir")
			isoWrite(t, cwd, "source.txt", "only in the source\n")
			before := sourceFingerprint(t, src)
			d := unitGraph(src, []string{"a"}, "a")
			d.Nodes["a"] = existsCheck(d.Nodes["a"], cwd, name)
			adapter, _ := editAdapter(t, func(t *testing.T, in agent.AgentExecutionInput, _ int) bool {
				isoWrite(t, filepath.Join(in.Workspace, "sub", "dir"), "made.txt", "made\n")
				return true
			})
			result := runWith(t, d, compose(adapter), gitOptions(newGitWorkspaces(t), ""))
			if check := onlyCheck(t, result); check.Verdict != want {
				t.Fatalf("verdict %s, want %s; %+v", check.Verdict, want, check)
			}
			if accepted := result.State == run.RunSucceeded; accepted != (want == events.CheckGreen) {
				t.Fatalf("state %s failure %+v", result.State, result.Failure)
			}
			requireSourceUntouched(t, src, before, result)
		})
	}
}
