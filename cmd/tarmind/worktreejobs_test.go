package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/canonpath"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/store"
)

// fakeTree is a job that empties when it is terminated, unless it is stuck.
type fakeTree struct {
	stuck      bool
	policy     proctree.Policy // the one of the last Terminate
	lingers    bool            // Terminate reports success and leaves it alive
	empty      bool
	terminated int
}

func (f *fakeTree) Empty() bool { return f.empty }

func (f *fakeTree) Terminate(_ context.Context, policy proctree.Policy) (proctree.Outcome, error) {
	f.terminated++
	f.policy = policy
	if f.stuck {
		return proctree.Outcome{Leaked: 1}, &proctree.LeakError{Leaked: 1}
	}
	f.empty = !f.lingers
	return proctree.Outcome{}, nil
}

// pathGit runs Git from PATH, so on every system, without the configuration of
// the user or the machine.
func pathGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	git := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	git.Dir = dir
	git.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	out, err := git.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// jobRepo creates a committed repository with Git from PATH, on every system.
func jobRepo(t *testing.T) string {
	t.Helper()
	dir, err := canonpath.Resolve(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pathGit(t, dir, "init", "-q")
	pathGit(t, dir, "commit", "-q", "--allow-empty", "-m", "base")
	return dir
}

// roadmap: F3.1-AC9
func TestWorktreeJobsEndOnlyTheTreesOfTheDirectory(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	worktree := filepath.Join(root, "wt-1")
	atRoot, below, sibling, source, unproven := &fakeTree{}, &fakeTree{}, &fakeTree{}, &fakeTree{}, &fakeTree{stuck: true}
	jobs := &worktreeJobs{}
	jobs.under(root)
	jobs.keep(worktree, atRoot)
	jobs.keep(filepath.Join(worktree, "sub"), below)
	jobs.keep(worktree+"0", sibling)
	jobs.keep(root, source)
	jobs.keep("", unproven)
	if err := jobs.End(context.Background(), worktree); err != nil {
		t.Fatal(err)
	}
	got := []int{atRoot.terminated, below.terminated, sibling.terminated, source.terminated, unproven.terminated}
	if !slices.Equal(got, []int{1, 1, 0, 0, 0}) {
		t.Fatalf("terminated %v", got)
	}
	jobs.keep(worktree, unproven)
	var leak *proctree.LeakError
	for range 2 { // a tree that stays is tried again
		if err := jobs.End(context.Background(), worktree); !errors.As(err, &leak) {
			t.Fatal(err)
		}
	}
	if unproven.terminated != 2 || atRoot.terminated != 1 {
		t.Fatalf("terminated %d and %d", unproven.terminated, atRoot.terminated)
	}
}

// A termination that reports success proves nothing without an empty tree.
//
// roadmap: F3.1-AC9
func TestAJobThatIsNotProvenEmptyFailsTheRemoval(t *testing.T) {
	t.Parallel()
	jobs := &worktreeJobs{}
	directory := t.TempDir()
	jobs.under(directory)
	jobs.keep(directory, &fakeTree{lingers: true})
	if err := jobs.End(context.Background(), directory); err == nil {
		t.Fatal("a live tree passed for ended")
	}
}

// A tree elsewhere is not held, and a finished one is let go at the next start.
//
// roadmap: F3.1-AC9
func TestOnlyLiveTreesBelowTheWorktreeRootAreHeld(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "worktrees")
	jobs := &worktreeJobs{}
	jobs.keep(filepath.Join(root, "early"), &fakeTree{}) // no root yet
	jobs.under(root)
	finished, live := &fakeTree{}, &fakeTree{}
	jobs.keep(filepath.Dir(root), &fakeTree{})
	jobs.keep(root+"0", &fakeTree{})
	jobs.keep(filepath.Join(root, "a"), finished)
	finished.empty = true
	jobs.keep(filepath.Join(root, "b"), live)
	if len(jobs.kept) != 1 || jobs.kept[0].tree != ownedTree(live) {
		t.Fatalf("held %d trees", len(jobs.kept))
	}
}

// A second interrupt reaches the termination of a tree.
//
// roadmap: F3.1-AC9
func TestEndingATreeTakesTheEscalationOfTheRun(t *testing.T) {
	t.Parallel()
	kill := make(chan struct{})
	tree, directory := &fakeTree{}, t.TempDir()
	jobs := &worktreeJobs{}
	jobs.under(directory)
	jobs.keep(directory, tree)
	if err := jobs.End(proctree.WithEscalation(context.Background(), kill), directory); err != nil {
		t.Fatal(err)
	}
	if tree.policy.Escalate != (<-chan struct{})(kill) {
		t.Fatal("the escalation was not passed on")
	}
}

// roadmap: F3.1-AC9
func TestOnlyWindowsKeepsTreesForWorktrees(t *testing.T) {
	t.Parallel()
	if newWorktreeJobs("linux") != nil || newWorktreeJobs("darwin") != nil || newWorktreeJobs("windows") == nil {
		t.Fatal("wrong systems")
	}
	// A run without a record still keeps the trees of its executors.
	record := processRecorders{jobs: &worktreeJobs{}}
	recorder := record.nodes(store.ProcessShell)("a")
	if _, keeps := recorder.(proctree.Keeper); !keeps || recorder.Starting() != nil {
		t.Fatalf("%T records or does not keep", recorder)
	}
}

// requireProcessAdvice shows the refusal as `run` does: it names the process as
// the reason and never offers a forced removal of the worktree.
func requireProcessAdvice(t *testing.T, refusal error, path string) {
	t.Helper()
	var advised interface {
		CleanupAdvice() string
		MountRefused() bool
		ProcessAlive() bool // the runtime's class process_alive
	}
	if !errors.As(refusal, &advised) || !advised.ProcessAlive() || advised.MountRefused() {
		t.Fatalf("not a refusal because of a process: %v", refusal)
	}
	var human strings.Builder
	retained := run.RetainedWorkspace{NodeID: "a", Path: path, Reason: events.ReleaseCleanupError, CleanupAdvice: advised.CleanupAdvice()}
	if err := renderIsolation(&human, &run.IsolationResult{Retained: []run.RetainedWorkspace{retained}}); err != nil {
		t.Fatal(err)
	}
	want := "    not removed: a process that was started in the worktree may still be running, so nothing more was deleted. " +
		"It normally ends when Tarmind (this command, or serve) stops. If it still runs after that, end it. " +
		"Then delete the worktree; do not run git worktree remove --force while it runs\n"
	if text := human.String(); !strings.Contains(text, want) || strings.Contains(text, "delete it manually") {
		t.Fatalf("output:\n%s", text)
	}
}

// The manager of a run gets the jobs of that run: a job that cannot be emptied
// keeps the worktree.
//
// roadmap: F3.1-AC9
func TestAStuckJobKeepsTheWorktreeOfARun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	jobs := &worktreeJobs{}
	manager := &gitWorkspaces{root: filepath.Join(t.TempDir(), "worktrees")}
	manager.record = processRecorders{jobs: jobs}
	source, err := manager.Preflight(ctx, jobRepo(t))
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := manager.Create(ctx, source, "run", "node")
	if err != nil {
		t.Fatal(err)
	}
	stuck := &fakeTree{stuck: true}
	jobs.keep(workspace.Path(), stuck)
	err = manager.Remove(ctx, workspace)
	if err == nil {
		t.Fatal("removed while its job is alive")
	}
	requireProcessAdvice(t, err, workspace.Path())
	if _, err := os.Stat(workspace.Path()); err != nil {
		t.Fatal(err)
	}
	stuck.stuck = false
	if err := manager.Remove(ctx, workspace); err != nil {
		t.Fatal(err)
	}
}
