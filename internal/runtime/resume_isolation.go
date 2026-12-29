package runtime

import (
	"context"
	"errors"
	"fmt"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// Resuming isolated units (F3.3 FR6, ADR-0070 decision 5). Kept units stay on
// the integration ref. Before a node starts, the ref loses the unit of an
// uncertain node that reached it, and the worktrees of retried node runs are
// discarded. A resume that only finishes the run leaves the ref alone and treats
// the worktree of an uncertain unit like that of a cancelled node.

// ResumeWorkspaces is what Resume needs of the WorkspaceManager of a graph with
// isolated nodes, beyond what a run needs. Error texts must be safe to show.
type ResumeWorkspaces interface {
	WorkspaceManager
	// PreflightAt is Preflight with the base commit of the first process, which
	// must still exist.
	PreflightAt(ctx context.Context, sourceWorkspace, baseSHA string) (WorkspaceSource, error)
	// ResetIntegration moves tipRef with a compare-and-swap; it never overwrites
	// a tip it was not told about.
	ResetIntegration(ctx context.Context, source WorkspaceSource, tipRef string, reset resume.IntegrationReset) error
	// Adopt returns the workspace that an earlier process left: nil and no error
	// when nothing is there, and an error with a workspace that only names the
	// path when it cannot be proven to be that node run's own. Remove accepts
	// only a workspace returned without an error.
	Adopt(ctx context.Context, source WorkspaceSource, abandoned AbandonedWorkspace) (Workspace, error)
}

// AbandonedWorkspace names the worktree of a node run of an earlier process.
// RecordedPath is what the log says and is untrusted.
type AbandonedWorkspace struct{ RunID, NodeRunID, RecordedPath string }

// ResumeStoppedError reports that Resume appended run_resumed and then could not
// prepare the isolated units: no node started and the run stays interrupted, so
// that it can be resumed again.
type ResumeStoppedError struct{ cause error }

func (e *ResumeStoppedError) Error() string {
	return "no node was started and the run stays interrupted, so it can be resumed again: " + e.cause.Error()
}

// Unwrap returns the failure.
func (e *ResumeStoppedError) Unwrap() error { return e.cause }

// preflightWorkspaces is the manager preflight asks: in a resume, one that keeps
// the recorded base commit.
func (o Options) preflightWorkspaces() WorkspaceManager {
	resumed, ok := o.Workspaces.(ResumeWorkspaces)
	if !ok || o.resumeBase == "" {
		return o.Workspaces
	}
	return atBase{ResumeWorkspaces: resumed, base: o.resumeBase}
}

// atBase answers Preflight with PreflightAt. It forwards the optional directory
// mapping, which embedding the interface would hide.
type atBase struct {
	ResumeWorkspaces
	base string
}

func (a atBase) Preflight(ctx context.Context, sourceWorkspace string) (WorkspaceSource, error) {
	return a.PreflightAt(ctx, sourceWorkspace, a.base)
}

func (a atBase) Repository(ctx context.Context, cwd string) (string, error) {
	directories, ok := a.ResumeWorkspaces.(WorkspaceDirectories)
	if !ok {
		return "", errors.New("the configured workspace manager cannot find repositories")
	}
	return directories.Repository(ctx, cwd)
}

func (a atBase) Directory(ctx context.Context, source WorkspaceSource, cwd string) (string, error) {
	directories, ok := a.ResumeWorkspaces.(WorkspaceDirectories)
	if !ok {
		return "", errors.New("the configured workspace manager cannot map directories")
	}
	return directories.Directory(ctx, source, cwd)
}

// checkResumeWorkspaces requires a manager that can resume for a graph with
// isolated nodes. Without any manager, a resume that runs nodes fails preflight
// as a run does.
func checkResumeWorkspaces(definition *graph.Definition, options Options) error {
	isolated, err := isolatedNodes(definition)
	if err != nil || len(isolated) == 0 || options.Workspaces == nil {
		return err
	}
	if _, ok := options.Workspaces.(ResumeWorkspaces); !ok {
		return errors.New("resume: the workspace manager cannot resume isolated nodes")
	}
	return nil
}

// checkReset ties a planned reset to the kept tip of the log.
func checkReset(plan resume.Plan, recorded resume.Isolation) error {
	if reset := plan.ResetIntegration; reset != nil && (reset.From == "" || reset.To != recorded.KeptTip || len(plan.Retried) == 0) {
		return errors.New("resume: the planned reset of the integration ref does not belong to the log")
	}
	return nil
}

// checkSameSource refuses a resume whose graph now leads to another repository
// than the one the units of the run were built in.
func checkSameSource(isolation isolationPlan, recorded resume.Isolation) error {
	if isolation.active() && recorded.SourceRoot != "" && isolation.source.Root != recorded.SourceRoot {
		return &resume.Refusal{Code: resume.CodeWorkspaceMissing, Detail: "the isolated nodes now lead to another source repository than the one of the run"}
	}
	return nil
}

// applyIsolation runs after run_resumed and before any node starts. Nothing is
// moved or deleted when run_resumed did not reach the log.
func (r resumedRun) applyIsolation(ctx context.Context, m *runMachine) error {
	if !m.isolation.active() {
		return nil
	}
	m.restoreUnits(r.recorded.Isolation)
	if m.logLost() {
		return nil
	}
	var retried []string
	for _, id := range r.Plan.Retried {
		if m.isolation.nodes[id] {
			retried = append(retried, id)
		}
	}
	if reset := r.Plan.ResetIntegration; reset != nil {
		if len(retried) == 0 {
			return errors.New("no retried node is isolated, so the integration ref is left as it is")
		}
		if err := m.resetIntegration(ctx, retried[0], *reset); err != nil {
			return err
		}
	}
	for _, id := range retried {
		m.discardAbandoned(ctx, id, r.recorded.Nodes[id])
	}
	return nil
}

// restoreUnits gives the result the integration ref and the units that earlier
// processes built. Their worktrees are not this process's to release.
func (m *runMachine) restoreUnits(recorded resume.Isolation) {
	runID := string(m.result.RunID)
	if ref, err := m.isolation.manager.IntegratedRef(runID); err == nil && recorded.KeptTip != "" {
		m.tipRef, m.tipCommit = ref, recorded.KeptTip
	}
	for _, unit := range recorded.Kept {
		if ref, err := m.isolation.manager.UnitRef(runID, unit.NodeID); err == nil {
			m.worktrees[unit.NodeID] = &isolatedWorkspace{unitRef: ref, unitCommit: unit.UnitCommit, integrated: true, released: true}
		}
	}
}

// resumeWorkspaces is the manager of the calls made for the node id.
func (p isolationPlan) resumeWorkspaces(id string) (ResumeWorkspaces, error) {
	if scoped, ok := p.managerFor(id).(ResumeWorkspaces); ok {
		return scoped, nil
	}
	return nil, errors.New("the workspace manager cannot resume isolated nodes")
}

// resetIntegration is bounded and detached from cancellation, so that a cancel
// cannot leave it half decided.
func (m *runMachine) resetIntegration(ctx context.Context, id string, reset resume.IntegrationReset) error {
	manager, err := m.isolation.resumeWorkspaces(id)
	if err != nil {
		return err
	}
	ref, err := manager.IntegratedRef(string(m.result.RunID))
	if err != nil {
		return err
	}
	bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), m.isolation.timeout)
	defer cancel()
	if err := manager.ResetIntegration(bounded, m.isolation.source, ref, reset); err != nil {
		return fmt.Errorf("resetting the integration ref %s: %w", ref, err)
	}
	return nil
}

// adoptAbandoned finds the worktree of the node run that recorded describes; nil
// when there is none.
func (m *runMachine) adoptAbandoned(ctx context.Context, id string, recorded resume.RecordedNode) *isolatedWorkspace {
	manager, err := m.isolation.resumeWorkspaces(id)
	var handle Workspace
	if err == nil {
		bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), m.isolation.timeout)
		defer cancel()
		handle, err = manager.Adopt(bounded, m.isolation.source, AbandonedWorkspace{RunID: string(m.result.RunID), NodeRunID: string(recorded.NodeRunID), RecordedPath: recorded.WorkspacePath})
	}
	found := &isolatedWorkspace{handle: handle, path: recorded.WorkspacePath, doubt: err}
	if handle != nil {
		found.path = handle.Path()
	}
	if handle == nil && err == nil || found.path == "" {
		return nil
	}
	return found
}

// discardAbandoned removes the worktree of a node run that --retry replaces
// (FR6), whatever the retention setting. What cannot be removed stays, is
// reported like one of a live run and does not stop the retry, which has its own
// directory. The log can name a removal only under --retain-worktrees never;
// otherwise run_resumed, which lists the retried node, stands for it.
func (m *runMachine) discardAbandoned(ctx context.Context, id string, recorded resume.RecordedNode) {
	w := m.adoptAbandoned(ctx, id, recorded)
	if w == nil {
		return
	}
	released := events.WorkspaceReleasedPayload{Action: events.WorkspaceRetained, Path: w.path}
	m.removeInto(ctx, w, &released)
	if released.Action == events.WorkspaceRemoved {
		if m.isolation.policy != RetainNever {
			return
		}
		released.Reason = events.ReleasePolicyNever
	} else {
		m.abandoned = append(m.abandoned, run.RetainedWorkspace{NodeID: id, Path: w.path, Reason: released.Reason, CleanupAdvice: w.advice})
	}
	if released.Validate() == nil {
		m.appendEvent(events.Event{Type: events.WorkspaceReleased, NodeID: id, NodeRunID: recorded.NodeRunID, Payload: released})
	}
}

// releaseAtFinish gives a resume that only finishes the run what it needs to
// report the units of the run, and hands the worktrees of uncertain units to the
// release of finish, which applies the retention setting.
func (r resumedRun) releaseAtFinish(ctx context.Context, m *runMachine) {
	isolation := r.finishingIsolation(ctx)
	if !isolation.active() {
		return
	}
	m.isolation = isolation
	m.restoreUnits(r.recorded.Isolation)
	for _, id := range r.Plan.Uncertain {
		if !isolation.nodes[id] || m.logLost() {
			continue
		}
		if w := m.adoptAbandoned(ctx, id, r.recorded.Nodes[id]); w != nil {
			m.worktrees[id] = w
		}
	}
}

// finishingIsolation is what a finishing resume, which has no preflight, knows
// of the isolation: the source repository is the one the log records. It is zero
// when no worktree was ever recorded.
func (r resumedRun) finishingIsolation(ctx context.Context) isolationPlan {
	nodes, err := isolatedNodes(r.definition)
	recorded := r.recorded.Isolation
	if err != nil || len(nodes) == 0 || recorded.SourceRoot == "" || r.options.Workspaces == nil {
		return isolationPlan{}
	}
	plan := isolationPlan{manager: r.options.Workspaces, policy: r.options.RetainWorktrees, timeout: r.options.CleanupTimeout, nodes: nodes,
		source: WorkspaceSource{Root: recorded.SourceRoot, BaseSHA: recorded.BaseSHA}}
	plan.source.LineEndings, plan.guard = observeRecordedSource(ctx, recorded.SourceRoot)
	if plan.timeout <= 0 {
		plan.timeout = defaultCleanupTimeout
	}
	if plan.policy == "" {
		plan.policy = RetainFailed
	}
	return plan
}

// observeRecordedSource reads the line endings that preflight reads for other
// runs (ADR-0082 section 1a) and captures the source with them. When they cannot
// be read there is no capture either, so the guard reports indeterminate.
func observeRecordedSource(ctx context.Context, root string) (gitstate.LineEndings, sourceGuard) {
	lineEndings, err := gitstate.EffectiveLineEndings(ctx, root)
	if err != nil {
		return gitstate.LineEndings{}, sourceGuard{}
	}
	return lineEndings, captureSourceGuard(gitstate.WithLineEndings(ctx, lineEndings), root)
}
