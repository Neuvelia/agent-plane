package runtime_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/worktree"
)

// Resuming a run that was cut around a paths.write violation (F3.9a T7), with
// real Git worktrees.

// resumableGit adds what a resume needs of the workspace manager.
type resumableGit struct{ *gitWorkspaces }

func (g resumableGit) PreflightAt(ctx context.Context, source, base string) (runtime.WorkspaceSource, error) {
	src, err := worktree.PreflightAt(ctx, source, g.root, base)
	if err != nil {
		return runtime.WorkspaceSource{}, err
	}
	if g.mgr == nil {
		if g.mgr, err = worktree.NewManager(g.root); err != nil {
			return runtime.WorkspaceSource{}, err
		}
	}
	return runtime.WorkspaceSource{Root: src.Root, BaseSHA: src.BaseSHA, LineEndings: src.LineEndings}, nil
}

func (g resumableGit) ResetIntegration(ctx context.Context, s runtime.WorkspaceSource, tipRef string, reset resume.IntegrationReset) error {
	return g.mgr.ResetIntegration(ctx, worktreeSource(s), tipRef, reset.From, reset.To)
}

func (g resumableGit) Adopt(ctx context.Context, s runtime.WorkspaceSource, abandoned runtime.AbandonedWorkspace) (runtime.Workspace, error) {
	h, err := g.mgr.Adopt(ctx, worktreeSource(s), worktree.Abandoned(abandoned))
	if h == nil {
		return nil, err
	}
	return gitHandle{h}, err
}

// cutContainedRun runs one contained writer whose violation late finds, and
// keeps the log up to the first event that last accepts.
func cutContainedRun(t *testing.T, edit func(t *testing.T, dir string), lateAt int, last func(events.Event) bool) (crashed, *graph.Definition, *loopAdapter) {
	t.Helper()
	d, a := oneWriter(t, writtenRepo(t), edit)
	workspaces := newGitWorkspaces(t)
	calls := 0
	late := deliveredSeam{gitWorkspaces: workspaces, delivered: func(ctx context.Context, w runtime.Workspace) ([]string, error) {
		seen, err := workspaces.Delivered(ctx, w)
		if calls++; calls == lateAt {
			isoWrite(t, w.Path(), "late.txt", "late\n")
		}
		return seen, err
	}}
	log, values := &failingLog{}, &valueShelf{}
	options := containedOptions(late, graph.PolicyModeEnforce)
	options.Persist, options.AcceptedValues = log.persist, values
	runContained(t, d, compose(a), options)
	i := slices.IndexFunc(log.accepted, last)
	if i < 0 {
		t.Fatal("the run did not record the event")
	}
	return crashed{definition: d, log: log.accepted[:i+1], values: values}, d, a
}

// roadmap: F3.9-AC1
func TestResumeRefusesARunCutAfterAContainedViolation(t *testing.T) {
	stray := func(t *testing.T, dir string) { isoWrite(t, dir, "stray.txt", "x\n") }
	c, _, _ := cutContainedRun(t, stray, 0, func(e events.Event) bool { return e.Type == events.PolicyViolation })
	_, err := resume.Build(c.log, c.facts(), resume.Selection{Retry: []string{"a"}})
	var refusal *resume.Refusal
	if !errors.As(err, &refusal) || refusal.Code != resume.CodePolicyBlocked {
		t.Fatalf("Build = %v, want %s", err, resume.CodePolicyBlocked)
	}
}

// Cut after the attempt was accepted and before Integrate refused it, the log
// holds no violation: the node runs again and is held to paths.write again.
//
// roadmap: F3.9-AC1
func TestResumeCutBeforeAnIntegrateRefusalIsRefusedAgain(t *testing.T) {
	edit := func(t *testing.T, dir string) { isoWrite(t, dir, "src/in.txt", "changed\n") }
	// The second check follows the green Gate.
	c, d, a := cutContainedRun(t, edit, 2, func(e events.Event) bool { return e.Type == events.AttemptFinished })
	a.produce = func(_ context.Context, in agent.AgentExecutionInput, _ int) (agent.AgentExecutionOutput, error) {
		isoWrite(t, in.Workspace, "stray.txt", "x\n")
		return agent.AgentExecutionOutput{RawMetadata: []byte(`{"ok":true}`)}, nil
	}
	options := containedOptions(resumableGit{newGitWorkspaces(t)}, graph.PolicyModeEnforce)
	log := &failingLog{}
	options.Persist, options.AcceptedValues = log.persist, c.values
	result, err := runtime.Resume(context.Background(), d, c.resumption(t, c.facts(), resume.Selection{Retry: []string{"a"}}), compose(a), options)
	if err != nil {
		t.Fatal(err)
	}
	if log.count(events.PolicyViolation, "a") != 1 || log.count(events.WorkspaceIntegrated, "") != 0 || result.Failure == nil {
		t.Fatalf("the resumed node was not refused: failure %+v", result.Failure)
	}
}

// A hangup stops an agent that already left a file outside paths.write in its
// worktree. The file is not integrated, neither then nor by the resumed run,
// whose retry stays inside the patterns.
//
// roadmap: F3.9-AC1
func TestHangupLeftoverIsNotIntegratedByTheResumedRun(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	src := writtenRepo(t)
	d, a := oneWriter(t, src, nil)
	var leftover string
	a.produce = func(ctx context.Context, in agent.AgentExecutionInput, _ int) (agent.AgentExecutionOutput, error) {
		isoWrite(t, in.Workspace, "stray.txt", "x\n")
		leftover = filepath.Join(in.Workspace, "stray.txt")
		return agent.AgentExecutionOutput{}, stoppedWith(hangUp, endedStop{errOfTheCLI})(ctx, "")
	}
	options := containedOptions(resumableGit{newGitWorkspaces(t)}, graph.PolicyModeEnforce)
	s := runSuspended(t, ctx, d, compose(a), func(o *runtime.Options) {
		options.Persist, options.AcceptedValues = o.Persist, o.AcceptedValues
		*o = options
	})
	if _, err := os.Stat(leftover); err != nil {
		t.Fatalf("the hung-up attempt left no file: %v", err)
	}
	if n := s.log.count(events.WorkspaceIntegrated, ""); n != 0 {
		t.Fatalf("%d units integrated during the hangup", n)
	}

	c := crashed{definition: d, log: s.log.accepted, values: s.values}
	a.produce = func(_ context.Context, in agent.AgentExecutionInput, _ int) (agent.AgentExecutionOutput, error) {
		isoWrite(t, in.Workspace, "src/in.txt", "changed\n")
		return agent.AgentExecutionOutput{RawMetadata: []byte(`{"ok":true}`)}, nil
	}
	log := &failingLog{}
	options.Persist, options.AcceptedValues = log.persist, c.values
	result, err := runtime.Resume(context.Background(), d, c.resumption(t, c.facts(), resume.Selection{Retry: []string{"a"}}), compose(a), options)
	if err != nil {
		t.Fatal(err)
	}
	if result.State != run.RunSucceeded {
		t.Fatalf("state %s failure %+v", result.State, result.Failure)
	}
	iso := result.Isolation
	if got := isoGit(t, src, "diff", "--name-only", iso.BaseSHA, iso.IntegratedRef); got != "src/in.txt" {
		t.Fatalf("integrated changes = %q", got)
	}
}
