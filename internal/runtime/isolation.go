package runtime

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/domain/scope"
	"github.com/Neuvelia/tarmind/internal/gitstate"
)

const nodeTypeAgent = "agent"

const defaultCleanupTimeout = 30 * time.Second

// RetainPolicy selects which isolated worktrees outlive their node run
// (ADR-0024). Run-scoped refs are always kept; they are the deliverable.
type RetainPolicy string

const (
	// RetainNever removes every isolated worktree when its node run ends.
	RetainNever RetainPolicy = "never"
	// RetainFailed removes accepted-and-integrated worktrees and keeps the
	// rest. It is the default.
	RetainFailed RetainPolicy = "failed"
	// RetainAlways removes nothing.
	RetainAlways RetainPolicy = "always"
)

// WorkspaceSource is the repository an isolated run starts from; BaseSHA is
// resolved once by WorkspaceManager.Preflight.
type WorkspaceSource struct {
	Root    string
	BaseSHA string
	// LineEndings apply to every Git observation of the source and its worktrees.
	LineEndings gitstate.LineEndings
}

// Workspace is one isolated working directory created for a node run.
type Workspace interface {
	Path() string
	// CheckDirectory fails when the directory at relative, a path preflight
	// mapped, or the workspace itself was replaced and may lead elsewhere. A
	// missing directory is not an error. The error is safe to show.
	CheckDirectory(relative string) error
}

// WorkspaceSnapshot is the commit recorded for an accepted unit.
type WorkspaceSnapshot struct {
	Commit       string
	ChangedPaths int
}

// WorkspaceIntegration is the outcome of merging one unit onto the run's tip.
// On conflict nothing was written and TipCommit is the unchanged tip.
type WorkspaceIntegration struct {
	Conflict      bool
	ConflictPaths []string
	Omitted       int
	TipCommit     string
	ChangedPaths  int
	// OutOfScope lists, sorted, the paths outside the unit's rules. When it is
	// not empty nothing was integrated.
	OutOfScope []string
	// OutOfScopeByMerge says that only merging with another unit's rename
	// would put the unit's changes outside its rules.
	OutOfScopeByMerge bool
}

// IntegrationUnit is one unit to integrate.
type IntegrationUnit struct {
	Commit string
	// Rules, when set, are the only paths the unit may change (F3.9
	// requirement 15); nil restricts nothing.
	Rules *scope.Rules
}

// WorkspaceManager is the consumer-owned port to Git worktree isolation. The
// runtime owns lifecycle and acceptance state; implementations own Git and
// must never write the user's branch, index or working tree. Every error text
// must be safe to show: it is never copied into events.
type WorkspaceManager interface {
	Preflight(ctx context.Context, sourceWorkspace string) (WorkspaceSource, error)
	Create(ctx context.Context, source WorkspaceSource, runID, nodeRunID string) (Workspace, error)
	Snapshot(ctx context.Context, workspace Workspace, unitRef string) (WorkspaceSnapshot, error)
	// Delivered lists the paths, relative to the workspace root, that
	// integrating the workspace now would change compared with the base commit.
	// It changes nothing that a later command in the workspace can see.
	Delivered(ctx context.Context, workspace Workspace) ([]string, error)
	// Integrate builds only on recordedTip, the commit the run last recorded
	// for tipRef (empty: none yet). It integrates nothing of a unit that
	// changes a path outside the unit's rules.
	Integrate(ctx context.Context, source WorkspaceSource, tipRef, recordedTip string, unit IntegrationUnit) (WorkspaceIntegration, error)
	// Remove deletes the workspace. Its error may be a cleanupRefusal, whose
	// advice reaches the run result.
	Remove(ctx context.Context, workspace Workspace) error
	UnitRef(runID, nodeID string) (string, error)
	IntegratedRef(runID string) (string, error)
}

// isolationPlan is what preflight established about isolation for one run.
type isolationPlan struct {
	manager WorkspaceManager
	policy  RetainPolicy
	timeout time.Duration
	source  WorkspaceSource
	nodes   map[string]bool
	guard   sourceGuard
	// placements holds the resolved directories of every isolated node.
	placements map[string]nodePlacement
}

func (p isolationPlan) active() bool { return len(p.nodes) > 0 }

// isolationRequested reports whether a node asks for a worktree and rejects an
// unknown value. An absent value and "none" are the shared-checkout default.
func isolationRequested(n graph.NodeDefinition) (bool, error) {
	raw, present := n.Config["isolation"]
	if !present {
		return false, nil
	}
	switch raw {
	case "none":
		return false, nil
	case "worktree":
		return true, nil
	}
	return false, fmt.Errorf(`isolation must be "none" or "worktree", got %q`, fmt.Sprint(raw))
}

const (
	isolationSuggestion = "set isolation only on a loop Agent or loop Shell listed in units, in a clean Git repository, with a workspace manager configured"
	directorySuggestion = "use a directory of the source repository that is in the base commit: commit a file in it, or point the key at a parent directory that is already committed and reach the new directory from the command by a relative path"
)

func isolationFailure(d *graph.Definition, id, message string) error {
	return isolationDiagnostic(d, id, message, isolationSuggestion)
}

// placementFailure reports err, which stopped preflight from finding where an
// isolated node works. A refused directory gets its own suggestion: the node is
// eligible for isolation, only the directory it names is not usable.
func placementFailure(d *graph.Definition, id, step string, err error) error {
	suggestion := isolationSuggestion
	var refusal interface{ DirectoryRefused() bool }
	if errors.As(err, &refusal) && refusal.DirectoryRefused() {
		suggestion = directorySuggestion
	}
	return isolationDiagnostic(d, id, fmt.Sprintf("node %q: %s%v", id, step, err), suggestion)
}

func isolationDiagnostic(d *graph.Definition, id, message, suggestion string) error {
	return &run.PreflightError{Diagnostics: graph.ValidationResult{Diagnostics: []graph.Diagnostic{{
		Severity: graph.SeverityError, Code: "E_ISOLATION_PREFLIGHT", GraphID: d.ID,
		Location:   graph.DiagnosticLocation{NodeID: id, Path: "nodes." + id + ".config.isolation"},
		Message:    message,
		Suggestion: suggestion,
	}}}}
}

// preflightIsolation validates every node that opts in and resolves the single
// source repository, before run_started. Nothing is created or emitted here.
func preflightIsolation(ctx context.Context, d *graph.Definition, options Options) (isolationPlan, error) {
	policy := options.RetainWorktrees
	switch policy {
	case "":
		policy = RetainFailed
	case RetainNever, RetainFailed, RetainAlways:
	default:
		return isolationPlan{}, &run.PreflightError{Diagnostics: graph.ValidationResult{Diagnostics: []graph.Diagnostic{{
			Severity: graph.SeverityError, Code: "E_ISOLATION_RETAIN_POLICY", GraphID: d.ID,
			Message:    fmt.Sprintf("invalid retain-worktrees policy %q", string(policy)),
			Suggestion: "use never, failed or always",
		}}}}
	}
	nodes, err := isolatedNodes(d)
	if err != nil {
		return isolationPlan{}, err
	}
	timeout := options.CleanupTimeout
	if timeout <= 0 {
		timeout = defaultCleanupTimeout
	}
	plan := isolationPlan{manager: options.Workspaces, policy: policy, timeout: timeout, nodes: nodes}
	if !plan.active() {
		return plan, nil
	}
	ids := sortedKeys(nodes)
	if options.Workspaces == nil {
		return isolationPlan{}, isolationFailure(d, ids[0], fmt.Sprintf("node %q: isolation worktree needs a workspace manager; none is configured for this run", ids[0]))
	}
	plan.source, err = resolveIsolationSource(ctx, d, ids, options.preflightWorkspaces())
	if err != nil {
		return plan, err
	}
	if plan.placements, err = placeNodes(ctx, d, ids, plan); err != nil {
		return plan, err
	}
	plan.guard = captureSourceGuard(gitstate.WithLineEndings(ctx, plan.source.LineEndings), plan.source.Root)
	return plan, nil
}

// isolatedNodes returns the nodes that ask for a worktree and rejects any
// request on a node that cannot honor it.
func isolatedNodes(d *graph.Definition) (map[string]bool, error) {
	enrolled := make(map[string]bool, len(d.Units))
	for _, id := range d.Units {
		enrolled[id] = true
	}
	nodes := map[string]bool{}
	for _, id := range sortedDefinitionIDs(d) {
		n := d.Nodes[id]
		requested, err := isolationRequested(n)
		if err != nil {
			return nil, isolationFailure(d, id, fmt.Sprintf("node %q: %v", id, err))
		}
		if !requested {
			continue
		}
		if !graph.LoopProducer(n.Type) || n.Loop == nil || !enrolled[id] {
			return nil, isolationFailure(d, id, fmt.Sprintf("node %q: isolation worktree requires a loop-enabled Agent or Shell node listed in units", id))
		}
		nodes[id] = true
	}
	return nodes, nil
}

// resolveIsolationSource calls the manager once per distinct workspace string
// and requires every isolated node to resolve to one repository: a run has one
// integration ref, so a second repository would need its own result.
func resolveIsolationSource(ctx context.Context, d *graph.Definition, ids []string, manager WorkspaceManager) (WorkspaceSource, error) {
	var result WorkspaceSource
	resolved := map[string]WorkspaceSource{}
	for _, id := range ids {
		workspace, err := sourceWorkspace(ctx, d.Nodes[id], manager)
		if err != nil {
			return WorkspaceSource{}, placementFailure(d, id, "workspace isolation preflight failed: ", err)
		}
		source, seen := resolved[workspace]
		if !seen {
			if source, err = manager.Preflight(ctx, workspace); err != nil {
				return WorkspaceSource{}, isolationFailure(d, id, fmt.Sprintf("node %q: workspace isolation preflight failed: %v", id, err))
			}
			resolved[workspace] = source
		}
		if result.Root != "" && result.Root != source.Root {
			return WorkspaceSource{}, isolationFailure(d, id, fmt.Sprintf("node %q: all isolated nodes must share one source repository", id))
		}
		result = source
	}
	return result, nil
}

func sortedKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// isolatedWorkspace is the coordinator-owned lifecycle state of one node's
// worktree. No worker goroutine reads or writes it.
type isolatedWorkspace struct {
	handle     Workspace
	path       string
	unitRef    string
	unitCommit string
	integrated bool
	conflict   bool
	released   bool
	retained   bool
	reason     string
	advice     string // how to remove a kept worktree by hand; local to the run result
	// doubt is why a directory of an earlier process is not provably the node
	// run's own (F3.3); it is then never removed.
	doubt error
}

// isolationError carries a fixed, safe diagnostic code; the wrapped manager
// error stays local to the run result and never reaches an event.
type isolationError struct {
	code string
	err  error
}

func (e *isolationError) Error() string          { return e.err.Error() }
func (e *isolationError) Unwrap() error          { return e.err }
func (e *isolationError) DiagnosticCode() string { return e.code }

// prepareIsolated creates the node's worktree and records it. It runs on the
// coordinator, serially, so event order is deterministic.
func (m *runMachine) prepareIsolated(ctx context.Context, id string) error {
	handle, err := m.isolation.managerFor(id).Create(ctx, m.isolation.source, string(m.result.RunID), string(m.nodes[id].NodeRunID))
	if err != nil {
		return &isolationError{code: "E_WORKSPACE_CREATE", err: fmt.Errorf("creating isolated workspace for node %q: %w", id, err)}
	}
	prepared := events.WorkspacePreparedPayload{BaseSHA: m.isolation.source.BaseSHA, Mode: events.WorkspaceModeWorktree, Path: handle.Path(), SourceRoot: m.isolation.source.Root}
	if err := prepared.Validate(); err != nil {
		// A handle the trace cannot describe is unusable; give it back.
		if removeErr := m.removeBounded(ctx, handle); removeErr != nil {
			err = errors.Join(err, removeErr)
		}
		return &isolationError{code: "E_WORKSPACE_CREATE", err: fmt.Errorf("creating isolated workspace for node %q: %w", id, err)}
	}
	m.worktrees[id] = &isolatedWorkspace{handle: handle, path: handle.Path()}
	m.appendEvent(events.Event{Type: events.WorkspacePrepared, NodeID: id, NodeRunID: m.nodes[id].NodeRunID, Payload: prepared})
	return nil
}

// integrateIsolated snapshots an accepted unit and merges it onto the run's
// integration ref. It runs on the coordinator, in the sorted acceptance order,
// after the unit's values are frozen. It reports whether the node may succeed;
// on false the node has already been moved to its terminal state. Accepted
// values are never rewritten and no unit is rerun; a refusal under paths.write
// withdraws the values of the refused unit (refuseIntegration).
func (m *runMachine) integrateIsolated(ctx context.Context, id string, attempt events.AttemptID) bool {
	state := m.worktrees[id]
	fail := func(code, step string, err error) bool {
		return m.endUnintegrated(ctx, id, &isolationError{code: code, err: fmt.Errorf("%s for node %q: %w", step, id, err)})
	}
	if err := m.directoriesOf(id).check(ctx); err != nil {
		return m.endUnintegrated(ctx, id, err)
	}
	runID := string(m.result.RunID)
	unitRef, err := m.isolation.manager.UnitRef(runID, id)
	if err != nil {
		return fail("E_WORKSPACE_SNAPSHOT", "naming the unit ref", err)
	}
	tipRef, err := m.isolation.manager.IntegratedRef(runID)
	if err != nil {
		return fail("E_WORKSPACE_INTEGRATE", "naming the integration ref", err)
	}
	snapshot, err := m.isolation.manager.Snapshot(ctx, state.handle, unitRef)
	if err != nil {
		return fail("E_WORKSPACE_SNAPSHOT", "snapshotting the isolated workspace", err)
	}
	state.unitRef, state.unitCommit = unitRef, snapshot.Commit
	result, err := m.isolation.managerFor(id).Integrate(ctx, m.isolation.source, tipRef, m.tipCommit, m.integrationUnit(id, snapshot.Commit))
	if err != nil {
		return fail("E_WORKSPACE_INTEGRATE", "integrating the unit", err)
	}
	if len(result.OutOfScope) > 0 {
		return m.refuseIntegration(id, attempt, result)
	}
	if result.Conflict {
		return m.recordConflict(id, attempt, unitRef, snapshot.Commit, result, fail)
	}
	integrated := events.WorkspaceIntegratedPayload{UnitRef: unitRef, UnitCommit: snapshot.Commit, IntegratedRef: tipRef, IntegratedCommit: result.TipCommit, ChangedPaths: nonNegative(result.ChangedPaths)}
	if err := integrated.Validate(); err != nil {
		return fail("E_WORKSPACE_INTEGRATE", "validating the integration result", err)
	}
	state.integrated = true
	m.tipRef, m.tipCommit = tipRef, result.TipCommit
	m.appendEvent(events.Event{Type: events.WorkspaceIntegrated, NodeID: id, NodeRunID: m.nodes[id].NodeRunID, AttemptID: attempt, Payload: integrated})
	return true
}

// endUnintegrated ends an accepted node whose files could not be delivered:
// cancelled when err is the run's own cancellation, an executor failure
// otherwise. It returns false, the answer of integrateIsolated.
func (m *runMachine) endUnintegrated(ctx context.Context, id string, err error) bool {
	if ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		m.transitionNode(id, run.NodeCancelled)
		return false
	}
	m.nodes[id].Failure = &run.Failure{NodeID: id, Kind: run.FailureExecutor, Err: err}
	m.transitionNode(id, run.NodeFailed)
	return false
}

// recordConflict reports a merge conflict as evidence and ends the node as
// needing intervention, like an exhausted budget: the integration ref keeps its
// last clean tip, nothing is resolved, and accepted values stay recorded.
func (m *runMachine) recordConflict(id string, attempt events.AttemptID, unitRef, unitCommit string, result WorkspaceIntegration, fail func(code, step string, err error) bool) bool {
	paths, omitted := events.BoundWorkspacePaths(result.ConflictPaths)
	conflict := events.WorkspaceConflictPayload{UnitRef: unitRef, UnitCommit: unitCommit, TipCommit: result.TipCommit, Paths: paths, Omitted: omitted + nonNegative(result.Omitted)}
	if err := conflict.Validate(); err != nil {
		return fail("E_WORKSPACE_INTEGRATE", "validating the conflict report", err)
	}
	node := m.nodes[id]
	m.worktrees[id].conflict = true
	m.appendEvent(events.Event{Type: events.WorkspaceConflict, NodeID: id, NodeRunID: node.NodeRunID, AttemptID: attempt, Payload: conflict})
	node.Failure = &run.Failure{NodeID: id, Kind: run.FailureNeedsIntervention, Err: conflictError{}}
	m.transitionNode(id, run.NodeFailed)
	return false
}

type conflictError struct{}

func (conflictError) Error() string {
	return "accepted unit conflicts with the integrated result; resolve it manually"
}
func (conflictError) DiagnosticCode() string { return "E_WORKSPACE_CONFLICT" }

func nonNegative(n int) uint64 {
	if n < 0 {
		return 0
	}
	return uint64(n)
}

// releaseIsolated applies the retention policy to every isolated node run that
// has reached a terminal state and not been released yet, in sorted node order.
// It runs on the coordinator after workers have returned, so no agent process
// of a released node is alive. It uses a context detached from cancellation:
// a cancelled run must still clean up. Cleanup failure never changes status.
func (m *runMachine) releaseIsolated(ctx context.Context) {
	for _, id := range m.ids {
		w := m.worktrees[id]
		if w == nil || w.released {
			continue
		}
		switch m.nodes[id].State {
		case run.NodeSucceeded, run.NodeFailed, run.NodeCancelled:
		default:
			continue
		}
		w.released = true
		remove, reason := m.retention(id, w)
		released := events.WorkspaceReleasedPayload{Action: events.WorkspaceRetained, Reason: reason, Path: w.path}
		if remove {
			m.removeInto(ctx, w, &released)
		}
		w.retained, w.reason = released.Action == events.WorkspaceRetained, released.Reason
		m.appendEvent(events.Event{Type: events.WorkspaceReleased, NodeID: id, NodeRunID: m.nodes[id].NodeRunID, Payload: released})
	}
}

// isolationResult summarizes coordinator-owned state for the run result.
func (m *runMachine) isolationResult() *run.IsolationResult {
	if !m.isolation.active() {
		return nil
	}
	result := &run.IsolationResult{BaseSHA: m.isolation.source.BaseSHA, IntegratedRef: m.tipRef, IntegratedCommit: m.tipCommit}
	for _, id := range m.ids {
		w := m.worktrees[id]
		if w == nil {
			continue
		}
		if w.unitCommit != "" {
			result.Units = append(result.Units, run.IsolatedUnit{NodeID: id, Ref: w.unitRef, Commit: w.unitCommit, Integrated: w.integrated})
		}
		if w.retained {
			result.Retained = append(result.Retained, run.RetainedWorkspace{NodeID: id, Path: w.path, Reason: w.reason, CleanupAdvice: w.advice})
		}
	}
	result.Retained = append(result.Retained, m.abandoned...)
	return result
}

// retention decides whether a terminal node run's worktree is removed and why.
func (m *runMachine) retention(id string, w *isolatedWorkspace) (remove bool, reason string) {
	node := m.nodes[id]
	why := events.ReleaseError
	switch {
	case w.integrated && node.State == run.NodeSucceeded:
		why = events.ReleaseIntegrated
	case w.conflict:
		why = events.ReleaseConflict
	case node.State == run.NodeCancelled:
		why = events.ReleaseCancelled
	case node.Failure != nil && node.Failure.Kind == run.FailureNeedsIntervention:
		why = events.ReleaseExhausted
	}
	switch m.isolation.policy {
	case RetainNever:
		if why != events.ReleaseIntegrated {
			why = events.ReleasePolicyNever
		}
		return true, why
	case RetainAlways:
		return false, events.ReleasePolicyAlways
	}
	return why == events.ReleaseIntegrated, why
}

// endUnprepared ends a node whose worktree could not be created: cancelled when
// the run is being cancelled, an executor failure otherwise.
func (m *runMachine) endUnprepared(ctx context.Context, id string, err error) {
	if ctx.Err() != nil {
		m.transitionNode(id, run.NodeCancelled)
		return
	}
	m.nodes[id].Failure = &run.Failure{NodeID: id, Kind: run.FailureExecutor, Err: err}
	m.transitionNode(id, run.NodeFailed)
}
