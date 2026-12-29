package runtime_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// resumingWorkspaces records what a resume does to what an earlier process left.
type resumingWorkspaces struct {
	*fakeWorkspaces
	resets, adoptions int
}

func (r *resumingWorkspaces) PreflightAt(ctx context.Context, source, _ string) (runtime.WorkspaceSource, error) {
	return r.Preflight(ctx, source)
}

func (r *resumingWorkspaces) ResetIntegration(context.Context, runtime.WorkspaceSource, string, resume.IntegrationReset) error {
	r.resets++
	return nil
}

func (r *resumingWorkspaces) Adopt(context.Context, runtime.WorkspaceSource, runtime.AbandonedWorkspace) (runtime.Workspace, error) {
	r.adoptions++
	return nil, nil
}

func (*resumingWorkspaces) Repository(_ context.Context, cwd string) (string, error) { return cwd, nil }

func (*resumingWorkspaces) Directory(_ context.Context, _ runtime.WorkspaceSource, cwd string) (string, error) {
	return cwd, nil
}

// cutIsolatedUnit is a run killed after the unit of a reached the integration
// ref and before a was recorded as integrated.
func cutIsolatedUnit(t *testing.T) (crashed, resume.Facts, string) {
	t.Helper()
	source := t.TempDir()
	definition := shellUnits(map[string]graph.NodeDefinition{"a": isolatedShell(source, "true", 1)})
	log := newSynthetic(t, definition).
		add("a", events.NodeStarted, events.NodeStartedPayload{}).
		add("a", events.WorkspacePrepared, events.WorkspacePreparedPayload{BaseSHA: fakeBaseSHA, Mode: events.WorkspaceModeWorktree, Path: "/w", SourceRoot: source}).log
	c := crashed{definition: definition, values: &valueShelf{}, log: log}
	facts := c.facts()
	facts.Integration = resume.IntegrationRef{Observed: true, Tip: fakeCommit(2), TipParents: []string{fakeBaseSHA, fakeCommit(1)}, UnitTips: map[string]string{"a": fakeCommit(1)}}
	return c, facts, source
}

func resumeIsolated(t *testing.T, c crashed, resumption runtime.Resumption, persisted *failingLog) (*resumingWorkspaces, error) {
	t.Helper()
	workspaces := &resumingWorkspaces{fakeWorkspaces: &fakeWorkspaces{root: t.TempDir()}}
	options := baseOptions(persisted, c.values)
	options.Workspaces = workspaces
	_, err := runtime.Resume(context.Background(), c.definition, resumption, shellRunner{agents: compose(newLoopAdapter())}, options)
	return workspaces, err
}

func TestResumeMovesAndDeletesNothingWithoutAPersistedRunResumed(t *testing.T) {
	c, facts, _ := cutIsolatedUnit(t)
	retry := c.resumption(t, facts, resume.Selection{Retry: []string{"a"}})
	if w, _ := resumeIsolated(t, c, retry, &failingLog{}); w.resets != 1 || w.adoptions != 1 {
		t.Fatalf("a persisted resume made %d resets and %d adoptions", w.resets, w.adoptions)
	}
	if w, _ := resumeIsolated(t, c, retry, &failingLog{failAt: 1}); w.resets+w.adoptions != 0 {
		t.Fatalf("%d resets, %d adoptions", w.resets, w.adoptions)
	}
}

func TestFinishingResumeDeletesNothingWithoutAPersistedRunResumed(t *testing.T) {
	c, facts, _ := cutIsolatedUnit(t)
	c.log = append(c.log, cancelRecorded(&synthetic{t: t, graphID: c.definition.ID, version: c.log[0].GraphVersion, log: c.log}).log[len(c.log):]...)
	finish := c.resumption(t, facts, resume.Selection{})
	if w, _ := resumeIsolated(t, c, finish, &failingLog{}); w.adoptions != 1 {
		t.Fatalf("a persisted resume made %d adoptions", w.adoptions)
	}
	if w, _ := resumeIsolated(t, c, finish, &failingLog{failAt: 1}); w.adoptions != 0 {
		t.Fatalf("%d adoptions", w.adoptions)
	}
}

func TestResumeRefusesAnotherSourceRepository(t *testing.T) {
	c, facts, source := cutIsolatedUnit(t)
	retry := c.resumption(t, facts, resume.Selection{Retry: []string{"a"}})
	for i, e := range c.log {
		if p, ok := e.Payload.(events.WorkspacePreparedPayload); ok {
			p.SourceRoot = source + "-first"
			c.log[i].Payload = p
		}
	}
	appended := &failingLog{}
	_, err := resumeIsolated(t, c, retry, appended)
	var refusal *resume.Refusal
	if !errors.As(err, &refusal) || refusal.Code != resume.CodeWorkspaceMissing || len(appended.accepted) != 0 {
		t.Fatalf("%v, appended %d", err, len(appended.accepted))
	}
}

func TestResumeRefusesAResetThatDoesNotBelongToTheLog(t *testing.T) {
	c, facts, _ := cutIsolatedUnit(t)
	retry := c.resumption(t, facts, resume.Selection{Retry: []string{"a"}})
	retry.Plan.ResetIntegration = &resume.IntegrationReset{From: fakeCommit(2), To: fakeCommit(9)}
	appended := &failingLog{}
	w, err := resumeIsolated(t, c, retry, appended)
	if err == nil || !strings.Contains(err.Error(), "does not belong to the log") || len(appended.accepted) != 0 || w.resets != 0 {
		t.Fatalf("%v, appended %d, %d resets", err, len(appended.accepted), w.resets)
	}
}
