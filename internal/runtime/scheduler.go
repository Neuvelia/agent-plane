package runtime

import (
	"context"
	"errors"
	"fmt"
	"github.com/Neuvelia/tarmind/internal/app/trace"
	"github.com/Neuvelia/tarmind/internal/domain/blastradius"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/domain/scope"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
	"sort"
	"sync"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// Executor runs one node with resolved inputs. Implementations must respect
// ctx and treat the supplied node definition as read-only. If execution ends
// because of cancellation, the returned error must wrap context.Canceled or
// context.DeadlineExceeded so the scheduler can distinguish it from a failure.
type Executor interface {
	ExecuteNode(context.Context, string, graph.NodeDefinition, map[string]graph.Value) (map[string]graph.Value, error)
}

// CorrelatedExecutor is optional; legacy executors keep the F0.4 API.
type CorrelatedExecutor interface {
	ExecuteNodeWithCorrelation(context.Context, string, graph.NodeDefinition, map[string]graph.Value, run.ExecutionCorrelation) (map[string]graph.Value, error)
}

// LogStreamingExecutor optionally reports bounded output chunks while a node
// executes. The observer may be called concurrently for separate streams; all
// callbacks must complete before ExecuteNodeWithLogs returns for complete logs.
// Calls after return are discarded once the worker closes the observer.
type LogStreamingExecutor interface {
	ExecuteNodeWithLogs(context.Context, string, graph.NodeDefinition, map[string]graph.Value, func(string, []byte)) (map[string]graph.Value, error)
}

// ExecutionObservation combines correlation and safe logs without provider types.
// Agent evidence is returned separately and committed only on success. Check
// observes at most one validated Gate fact, retained for green and red. Capture
// capabilities redact before truncation without exposing configured secrets.
type ExecutionObservation struct {
	// AttemptNumber is the 1-based produce attempt for loop producers, else 0.
	AttemptNumber      int
	ScopeBaseline      *gitstate.Baseline
	ScopeBaselineError error
	Feedback           *run.CorrectionFeedback
	Correlation        run.ExecutionCorrelation
	Log                func(string, []byte)
	Progress           func(events.Type, events.Payload)
	Check              func(events.GateCheckPayload)
	// Usage takes what an Agent call reported it used (F3.10a, ADR-0107), also
	// for a call that then fails. The first report of a call counts.
	Usage           func(events.UsageRecordedPayload)
	NewCheckCapture func() *CheckCapture
	// KeepCheckOutput, when not nil, takes the captures of a test command
	// before it starts, so that their complete output is kept (F3.5a).
	KeepCheckOutput func(stdout, stderr *CheckCapture)
	// LoopGate is set only when the executor runs a loop's embedded Gate: for an
	// open attempt (AttemptID set) or for the loop's baseline before attempt 1
	// (F1.4c, no AttemptID). Kinds that may run only there, such as test_command
	// (ADR-0042), refuse every other call.
	LoopGate bool
	// SecretEnv holds the resolved secrets of this node run (F3.8). It is empty
	// for nodes without assignment and for a loop's embedded Gate, prints only a
	// count and refuses serialization; only the process launcher reads it.
	SecretEnv secrets.Env
	// Launch holds the launcher restrictions of a Shell node run or of a loop's
	// test_command Gate (F3.9a T6a). It is empty for every other invocation.
	Launch LaunchRestrictions
	// CheckRoot is, for a loop Gate with confinement: required that runs in the
	// directory its graph names, that directory as preflight resolved it
	// (F3.9f). Empty means the Gate's own cwd, which must then hold no link.
	CheckRoot string
}
type ObservedExecutor interface {
	ExecuteNodeObserved(context.Context, string, graph.NodeDefinition, map[string]graph.Value, ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error)
}

// Options controls the maximum number of simultaneously running nodes.
// Zero selects the conservative default of one. Negative values are invalid.
type Options struct {
	MaxConcurrency int
	// LiveEvents receives sequenced events during execution. The caller must
	// consume while Run is active and must not close the channel until Run returns.
	// Delivery uses a bounded FIFO and never blocks execution. RunResult.Events
	// retains lifecycle/evidence and bounded progress with explicit omissions.
	// Nil disables live delivery.
	LiveEvents chan<- events.Event
	// LogRedactions are values replaced, in every form of secrets.Forms, in log events. Redaction
	// works across writes and is independent for stdout and stderr.
	LogRedactions []string
	// Decisions serves human nodes. A graph with a human node and no provider
	// fails preflight (ADR-0017).
	Decisions DecisionProvider
	// Persist records every retained event synchronously and in sequence order
	// (F2.9). A failure never stops the run and live subscribers stop receiving
	// events at the first error; it is reported in RunResult.PersistError and the
	// caller must treat the run as not durable (serve also cancels the run).
	Persist func(events.Event) error
	// AcceptedValues stores the outputs of accepted nodes for a later resume
	// (F3.3, ADR-0070). Setting it makes the run resumable and requires Persist:
	// node_finished then carries value_ref, and after a persist error the run
	// starts no node and no further attempt. Nil, the default, does neither.
	AcceptedValues AcceptedValues
	// RecordValues emits one bounded, redacted value_recorded fact per supplied
	// graph input and per accepted output port (ADR-0023). Off by default;
	// LogRedactions apply and must be valid UTF-8 when it is on.
	RecordValues bool
	// AttemptDiffs enables opt-in attempt_diff capture for loop Agent
	// producers (F2.8b, ADR-0026). Nil, the default, records nothing and does no
	// Git or filesystem work. LogRedactions apply to file content and paths and
	// must be valid UTF-8 when it is set.
	AttemptDiffs AttemptDiffer
	// ShellLogs keeps the complete, redacted stdout and stderr of every Shell
	// attempt as artifacts announced by artifact_recorded (F3.5, ADR-0074). Nil,
	// the default, keeps nothing and emits no such event; other node types never
	// produce one. A failed write is recorded as write_failed and never changes a
	// node's result.
	ShellLogs ShellLogs
	// CheckOutput keeps the complete, redacted stdout and stderr of the
	// test_command checks of attempts and baselines as test_output artifacts
	// (F3.5a, ADR-0099). Nil, the default, keeps nothing. A failed write never
	// changes a verdict.
	CheckOutput ShellLogs
	// Workspaces serves nodes with isolation: worktree (ADR-0024) and, when it
	// implements GoldenWorkspaces, loops with a golden_patch (ADR-0067). A graph
	// that asks for either and has no manager fails preflight; a graph that asks
	// for neither never touches it.
	Workspaces WorkspaceManager
	// RetainWorktrees selects which isolated worktrees outlive their node run.
	// The zero value means RetainFailed.
	RetainWorktrees RetainPolicy
	// resumeBase is set by Resume only: the base commit the log records, which
	// isolated nodes keep whatever HEAD is now (F3.3).
	resumeBase string
	// CleanupTimeout bounds each worktree removal so a hung Git cannot block
	// run_finished. Zero means 30 seconds.
	CleanupTimeout time.Duration
	// WorkspaceScanner looks for granted secret values in the files a node
	// changed (F3.8 requirement 13). Nil means such nodes record an unobserved
	// scan; nodes without a grant never reach it.
	WorkspaceScanner WorkspaceScanner
	// SecretResolver resolves the secrets that nodes are assigned through
	// secret_env (F3.8, ADR-0029). Nil means a runner without providers: a graph
	// that assigns a secret then fails preflight with secret_provider_unavailable.
	// Resolved values never enter Options, Result or events.
	SecretResolver SecretResolver
	// StoredMaterial lets preflight refuse a run whose graph or inputs hold the
	// value of a resolved secret, before run_started (F3.8 requirement 12).
	// Nil skips the check.
	StoredMaterial StoredMaterial
	// GraphVersion is the canonical encoding hashed into the run's graph
	// version (graph.Encoder). It is required: the runtime has no serialization
	// format of its own, and the composition root supplies the YAML adapter.
	GraphVersion graph.Encoder
	// PreflightWarnings receives, as the last preflight step before
	// run_started, what preflight found that does not stop the run (F3.9f
	// requirement 4). Nil shows nothing; an error stops the run before it
	// starts.
	PreflightWarnings func([]graph.Diagnostic) error
	// Clock stamps events. Required: the engine never reads the wall clock.
	Clock trace.Clock
	// IDs generates run, node-run and attempt identifiers. Required.
	IDs IDGenerator
	// RunMetadata describes the repository and engine for run_started (F2.9,
	// F3.6). Optional and best effort: it must degrade to empty fields when Git
	// or a repository is absent and can never fail or delay a run beyond ctx.
	RunMetadata func(context.Context) RunMetadata
	// OwnPreflight gives the processes of preflight (Git) an owner that outlives
	// the caller's wait for the run (F3.4, #555): preflight uses the returned
	// context and calls done when it ended, before run_started. It does not start
	// when ok is false. Nil means no such owner.
	OwnPreflight func(context.Context) (owned context.Context, done func(), ok bool)
	// TimeLimits tunes the authored-second unit and the abandon bound of
	// timeouts (F3.4). The zero value is the production behaviour.
	TimeLimits TimeLimits
	// CancelHandle, when set, lets a caller stop this run with the cause
	// user_cancel after recording it (ADR-0079). Nil offers no such cancel.
	CancelHandle *CancelHandle
	// Policy configures execution-policy evaluation (F3.9a T4, ADR-0029): the
	// runner's mode, the platform probe, the built mechanisms, scope-root
	// resolution and the permissions report shown before run_started.
	Policy PolicyOptions
}

// IDGenerator is the engine's source of identifiers; the composition root
// supplies random ones and tests supply deterministic ones.
type IDGenerator interface {
	NewRunID() (events.RunID, error)
	NewNodeRunID() (events.NodeRunID, error)
	NewAttemptID() (events.AttemptID, error)
}

type completedNode struct {
	baseline     *gitstate.Baseline
	id           string
	attemptID    events.AttemptID
	outputs      map[string]graph.Value
	evidence     *events.NodeEvidencePayload
	check        *events.GateCheckPayload
	checkInvalid bool
	diagnostics  []graph.Diagnostic
	diff         *attemptDiffResult
	// loopBaseline is set on the result of a loop's check baseline (F1.4c), for
	// which no attempt was started.
	loopBaseline *baselineOutcome
	err          error
	// timedOut: the node deadline ended this attempt while the run was live.
	// shutdown: the executor ignored cancellation and was abandoned.
	timedOut bool
	shutdown bool
	// interrupted: the call failed while the run or the node deadline was
	// stopping it, and it had observed no check.
	interrupted bool
	// unscanned: the stop came before the open scan window of the node run was
	// read, so nothing is known about its workspace.
	unscanned bool
	// endedAt is the clock reading taken by the worker as it returned: the end
	// of the node's duration_ms, however long the result waits to be recorded.
	endedAt time.Time
	// scan is what the node run's scan window found, set by the worker after
	// the final attempt and recorded by the coordinator.
	scan *workspaceScan
	// blocked is set by the worker when the node's policy refused its launch
	// in enforce mode, or by the coordinator when an enforce-mode run finds a
	// secret in the node's workspace (F3.9a T6b); the coordinator records it
	// and fails the node as policy_blocked.
	blocked *policyBlock
	// unverified is set when the writes of the attempt could not be checked
	// against its paths.write: nothing of it is accepted.
	unverified bool
}

const maxEventLogChunk = 16 * 1024

type runMachine struct {
	units      unitRegistry
	workspaces map[string]workspaceIdentity
	isolation  isolationPlan
	worktrees  map[string]*isolatedWorkspace
	// integrated and views are what views are built from and what was built
	// (view_node.go).
	integrated []integratedUnit
	views      map[string]builtView
	// abandoned are the worktrees still on disk that belong to no node run of
	// worktrees: of node runs given up by a resume, and of golden proofs.
	abandoned []run.RetainedWorkspace
	golden    map[string]goldenProof
	// checkRoots holds the resolved cwd of each confined test_command Gate.
	checkRoots map[string]string
	tipRef     string
	tipCommit  string
	definition *graph.Definition
	ids        []string
	nodes      map[string]*run.NodeResult
	resolved   map[string]map[string]graph.Value
	outputs    map[string]map[string]graph.Value
	result     run.Result
	emitter    *trace.Collector
	startedAt  time.Time
	metadata   RunMetadata
	// concurrency is the effective per-run bound recorded in run_started.
	concurrency int
	// shellLogs is Options.ShellLogs; nil keeps no Shell log artifact.
	shellLogs ShellLogs
	// checkOutput is Options.CheckOutput; nil keeps no test output.
	checkOutput ShellLogs
	// acceptedValues is Options.AcceptedValues; valueRefs holds what it returned
	// for each node about to succeed.
	acceptedValues AcceptedValues
	valueRefs      map[string]map[string]string
	nodeStarted    map[string]time.Time
	// nodeEnded holds, per node, when its last worker returned. It is written
	// by the coordinator from the worker results only.
	nodeEnded map[string]time.Time
	decisions DecisionProvider
	// asked holds, per human node that waited when the run was interrupted, the
	// request it recorded; written before the first worker starts. waiting lists
	// those of them that no batch has taken yet, sorted: they are running
	// already and go into the next batch before any ready node.
	asked      map[string]events.ApprovalRequestedPayload
	waiting    []string
	values     *valueRecorder
	diffs      *diffRecorder
	attemptIDs IDGenerator
	clock      trace.Clock
	// ctx is the run context, including the run deadline. It is read only to
	// derive the typed cancel cause for terminal reasons (ADR-0028).
	ctx context.Context
	// cancelRun cancels ctx with a typed cause; it does nothing when the run has
	// neither a deadline nor a cancel handle.
	cancelRun context.CancelCauseFunc
	// cancelMu orders the run-scoped cancel_requested against run_finished.
	// cancelReason is the reason of the cancel_requested that was sent.
	cancelMu     sync.Mutex
	cancelSent   bool
	cancelReason run.CancelReason
	// noCancelCause is set by a resume that fails the run while no node failed
	// and nothing asked it to stop: a node it cancels has no reason (F3.3-Q13).
	noCancelCause bool
	runEnded      bool
	// suspended: a hangup stops the run without ending it (suspend.go).
	suspended bool
	// grants is the in-memory secret environment per assigned node; read only by
	// secretEnvFor.
	grants map[string]secrets.Env
	// policy holds the policy_evaluated payload of each node that gets one.
	policy map[string]events.PolicyEvaluatedPayload
	// launch holds the launcher rules of each Shell node, and of each node with a
	// test_command Gate, that has any; read
	// only by launchFor.
	launch map[string]LaunchRestrictions
	// writes holds the paths.write rules of each node whose writes audit mode
	// records; read only by writeRulesFor.
	writes map[string]scope.Rules
	// contained holds the paths.write rules of each isolated Agent node of an
	// enforce-mode run (policy_contained.go). Read-only once the run started.
	contained map[string]scope.Rules
	// redaction is the run's redaction template, for evidence the coordinator
	// records itself.
	redaction *logRedactor
	// scanner and scans serve the workspace scan of granted nodes and of nodes
	// in writes (secret_scan.go).
	scanner WorkspaceScanner
	scans   scanBook
	// resultRedactor masks the copies snapshot returns; nil without redactions.
	resultRedactor *resultRedactor
	// limits applies the authored timeouts (Options.TimeLimits).
	limits TimeLimits
	// upstream maps each node to its direct producers; facts keeps what the
	// trace recorded about each node. Both feed the blast radius of an
	// approval request (F3.9d, blastradius.go).
	upstream blastradius.Dependencies
	facts    blastFacts
}

// Run executes one validated graph in memory. A non-nil error means preflight
// failed and no run started. Runtime failures are represented in RunResult.
// Callers must not mutate definition or inputs while Run is active.
func Run(ctx context.Context, definition *graph.Definition, inputs map[string]graph.Value, executor Executor, options Options) (_ run.Result, err error) {
	defer func() { err = shownRefusal(err) }()
	prepared, err := preflightRun(ctx, definition, inputs, executor, options)
	if err != nil {
		return run.Result{}, err
	}
	defer prepared.diffs.close() // every exit path, including a panic, removes scratch
	if err := prepared.announce(options); err != nil {
		return run.Result{}, err
	}
	// The run deadline and a cancel handle cancel a derived run context with a
	// typed cause. The emitter keeps the caller's context (live delivery).
	limit := authoredDeadline(definition, options)
	runCtx, cancelRun := runContext(ctx, limit, options.CancelHandle)
	defer cancelRun(nil)
	prepared.runCtx, prepared.cancelRun = runCtx, cancelRun
	if err := refuseHungUpStart(ctx, options); err != nil {
		return run.Result{}, err
	}
	machine, dependencies, err := initializeRun(ctx, definition, options, prepared)
	if err != nil {
		return run.Result{}, err
	}
	s := schedule{machine: machine, executor: executor, definition: definition, prepared: prepared, dependencies: dependencies}
	return s.execute(runCtx, limit), nil
}

func newRunMachine(ctx context.Context, definition *graph.Definition, options Options) (*runMachine, error) {
	version, err := runVersion(definition, options)
	if err != nil {
		return nil, err
	}
	runID, err := options.IDs.NewRunID()
	if err != nil {
		return nil, err
	}
	return buildRunMachine(ctx, definition, options, run.Result{GraphID: definition.ID, GraphVersion: version, RunID: runID, State: run.RunRunning})
}

// runVersion checks the options every run needs and returns the graph version.
func runVersion(definition *graph.Definition, options Options) (string, error) {
	if options.GraphVersion == nil || options.Clock == nil || options.IDs == nil {
		return "", errors.New("runtime options: GraphVersion, Clock and IDs are required")
	}
	return graph.SemanticVersion(definition, options.GraphVersion)
}

// buildRunMachine makes the machine of the identified run with every node
// pending under a new node-run ID.
func buildRunMachine(ctx context.Context, definition *graph.Definition, options Options, identity run.Result) (*runMachine, error) {
	ids := make([]string, 0, len(definition.Nodes))
	for id := range definition.Nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	m := &runMachine{
		ids:         ids,
		units:       unitRegistry{},
		nodes:       make(map[string]*run.NodeResult, len(ids)),
		resolved:    make(map[string]map[string]graph.Value, len(ids)),
		outputs:     make(map[string]map[string]graph.Value, len(ids)),
		result:      identity,
		nodeStarted: make(map[string]time.Time, len(ids)),
		nodeEnded:   make(map[string]time.Time, len(ids)),
		attemptIDs:  options.IDs,
		clock:       options.Clock,
		worktrees:   map[string]*isolatedWorkspace{},
		views:       map[string]builtView{},
		limits:      options.TimeLimits,
		concurrency: effectiveConcurrency(options),
		shellLogs:   options.ShellLogs,
		checkOutput: options.CheckOutput,

		acceptedValues: options.AcceptedValues,
		valueRefs:      map[string]map[string]string{},
	}
	for _, id := range ids {
		nodeRunID, err := options.IDs.NewNodeRunID()
		if err != nil {
			return nil, err
		}
		m.nodes[id] = &run.NodeResult{NodeID: id, NodeRunID: nodeRunID, State: run.NodePending}
	}
	m.emitter = trace.NewCollectorWithLiveEvents(ctx, options.Clock, identity.RunID, definition.ID, identity.GraphVersion, options.LiveEvents)
	m.emitter.SetPersist(options.Persist)
	if options.RunMetadata != nil {
		m.metadata = collectMetadata(ctx, options.RunMetadata)
	}
	return m, nil
}

func (m *runMachine) appendEvent(event events.Event) events.Event {
	recorded, err := m.emitter.Append(event)
	if err != nil {
		panic(fmt.Errorf("scheduler event invariant: %w", err))
	}
	m.facts.observe(recorded)
	return recorded
}

func (m *runMachine) record(id, from, to string) {
	event := events.Event{NodeID: id}
	if id == "" {
		if from == "" {
			event.Type = events.RunStarted
			event.Payload = events.RunStartedPayload{NodeCount: len(m.ids), RepoName: m.metadata.RepoName, RepoID: m.metadata.RepoID, RepoBranch: m.metadata.RepoBranch, RepoCommit: m.metadata.RepoCommit, RuntimeVersion: m.metadata.RuntimeVersion, MaxConcurrency: m.concurrency}
		} else {
			event.Type = events.RunFinished
			counts := events.NodeCounts{}
			for _, nodeID := range m.ids {
				switch m.nodes[nodeID].State {
				case run.NodeSucceeded:
					counts.Succeeded++
				case run.NodeFailed:
					counts.Failed++
				case run.NodeSkipped:
					counts.Skipped++
				case run.NodeCancelled:
					counts.Cancelled++
				}
			}
			failureKind, _ := eventFailure(m.result.Failure)
			switch {
			case to == string(run.RunCancelled):
				m.result.Reason = m.runCancelReason()
			case failureKind == string(run.FailureTimeout):
				m.result.Reason = run.CancelNodeTimeout
			}
			event.Payload = events.RunFinishedPayload{Status: to, DurationMS: m.clock.Now().Sub(m.startedAt).Milliseconds(), NodeCounts: counts, FailureKind: failureKind, Reason: string(m.result.Reason)}
		}
	} else {
		node := m.nodes[id]
		event.NodeRunID = node.NodeRunID
		switch to {
		case string(run.NodeReady):
			event.Type, event.Payload = events.NodeReady, events.NodeReadyPayload{}
		case string(run.NodeRunning):
			event.Type, event.Payload = events.NodeStarted, events.NodeStartedPayload{}
		default:
			failureKind, codes := eventFailure(node.Failure)
			if to == string(run.NodeCancelled) {
				// A node cancelled by the run cause follows the run-scoped
				// cancel_requested. The context.AfterFunc goroutine may not have
				// emitted it yet, so emit it here (once) before the terminal fact.
				m.requestRunCancel()
			}
			if to == string(run.NodeCancelled) && node.Reason == "" {
				node.Reason = m.cancelledNodeReason()
			}
			reason := ""
			if to == string(run.NodeCancelled) || failureKind == string(run.FailureTimeout) {
				reason = string(node.Reason)
			}
			if from == string(run.NodeRunning) {
				duration := m.endOf(id).Sub(m.nodeStarted[id]).Milliseconds()
				event.Type, event.Payload = events.NodeFinished, events.NodeFinishedPayload{Status: to, FailureKind: failureKind, Reason: reason, DiagnosticCodes: codes, DurationMS: &duration, ValueRef: m.valueRefs[id]}
			} else {
				event.Type, event.Payload = events.NodeTerminated, events.NodeTerminatedPayload{Status: to, FailureKind: failureKind, Reason: reason, DiagnosticCodes: codes}
			}
		}
	}
	recorded := m.appendEvent(event)
	if id == "" && from == "" {
		m.startedAt = recorded.Timestamp
	}
	if id != "" && to == string(run.NodeRunning) {
		m.nodeStarted[id] = recorded.Timestamp
	}
	m.result.Transitions = append(m.result.Transitions, run.StateTransition{Sequence: recorded.Sequence, NodeID: id, From: from, To: to})
}

// endOf is when the running node stopped working: the return of its last
// worker, or now when no worker ran it.
func (m *runMachine) endOf(id string) time.Time {
	if ended, ok := m.nodeEnded[id]; ok {
		return ended
	}
	return m.clock.Now()
}

func eventFailure(failure *run.Failure) (string, []string) {
	if failure == nil {
		return "", nil
	}
	codes := make([]string, 0, len(failure.Diagnostics))
	for _, diagnostic := range failure.Diagnostics {
		codes = append(codes, diagnostic.Code)
	}
	// Executors may expose a fixed safe code; raw error text is never an event.
	var diagnostic interface{ DiagnosticCode() string }
	if errors.As(failure.Err, &diagnostic) {
		if code := diagnostic.DiagnosticCode(); code != "" {
			codes = append(codes, code)
		}
	}
	sort.Strings(codes)
	return string(failure.Kind), codes
}

func (m *runMachine) transitionNode(id string, to run.NodeState) {
	from := m.nodes[id].State
	if !run.ValidNodeTransition(from, to) {
		panic(fmt.Sprintf("invalid scheduler node transition %q: %s -> %s", id, from, to))
	}
	m.nodes[id].State = to
	m.record(id, string(from), string(to))
}

func (m *runMachine) finish(ctx context.Context, to run.State) {
	m.cancelWaiting()
	m.releaseIsolated(ctx)
	m.reportSourceChanges(ctx)
	if !run.ValidRunTransition(m.result.State, to) {
		panic(fmt.Sprintf("invalid scheduler run transition: %s -> %s", m.result.State, to))
	}
	from := m.result.State
	if to == run.RunCancelled {
		m.requestRunCancel()
	}
	if !m.endRun(to) {
		m.endSuspended()
		return
	}
	m.result.State = to
	m.record("", string(from), string(to))
}

// endRun closes the run for every later cancel and reports whether it may end as
// to. A hangup that came first keeps a run whose nodes all succeeded from ending.
func (m *runMachine) endRun(to run.State) bool {
	m.cancelMu.Lock()
	defer m.cancelMu.Unlock()
	if to == run.RunSucceeded && m.suspendOnHangup() {
		return false
	}
	m.runEnded = true
	return true
}

//nolint:gocognit // legacy size, split in stage 3c of docs/audits/2026-11-16-clean-architecture-refactor-plan.md
func (m *runMachine) promoteReady(ctx context.Context, plan *graph.BindingPlan, graphInputs map[string]graph.Value, dependencies map[string][]string) []*run.Failure {
	var failures []*run.Failure
	for _, id := range m.ids {
		if ctx.Err() != nil {
			return failures
		}
		if m.nodes[id].State != run.NodePending {
			continue
		}
		ready := true
		for _, predecessor := range dependencies[id] {
			if m.nodes[predecessor].State != run.NodeSucceeded {
				ready = false
				break
			}
		}
		if !ready {
			continue
		}
		inputs, resolution := plan.ResolveNodeInputs(id, graphInputs, m.outputs)
		if ctx.Err() != nil {
			return failures
		}
		if !resolution.Valid() {
			failure := &run.Failure{NodeID: id, Kind: run.FailureBinding, Diagnostics: resolution.Diagnostics}
			m.nodes[id].Failure = failure
			m.transitionNode(id, run.NodeFailed)
			failures = append(failures, failure)
			continue
		}
		m.resolved[id] = inputs
		if !m.unlessSuspended(func() {
			m.recordSelectedInputs(id, plan.SelectedInputs(id), inputs)
			m.transitionNode(id, run.NodeReady)
		}) {
			return failures
		}
	}
	return failures
}

//nolint:nestif // legacy size, split in stage 3c of docs/audits/2026-11-16-clean-architecture-refactor-plan.md
func (m *runMachine) nextBatch(limit int) []string {
	batch := m.takeWaiting(limit)
	for _, id := range m.ids {
		if len(batch) < limit && m.nodes[id].State == run.NodeReady {
			conflict := false
			if m.workspaces != nil && m.definition.Nodes[id].Type == "agent" {
				for _, other := range batch {
					if m.definition.Nodes[other].Type == "agent" && workspaceConflict(m.workspaces[id], m.workspaces[other]) {
						conflict = true
						break
					}
				}
			}
			if conflict {
				continue
			}
			batch = append(batch, id)
		}
	}
	return batch
}

func (m *runMachine) allSucceeded() bool {
	for _, id := range m.ids {
		if m.nodes[id].State != run.NodeSucceeded {
			return false
		}
	}
	return true
}

func (m *runMachine) skipUnstarted() {
	for _, id := range m.ids {
		node := m.nodes[id]
		if node.State == run.NodePending || node.State == run.NodeReady {
			node.SkipReason = "run_failed"
			m.transitionNode(id, run.NodeSkipped)
		}
	}
}

func (m *runMachine) cancelUnstarted() {
	for _, id := range m.ids {
		state := m.nodes[id].State
		if state == run.NodePending || state == run.NodeReady {
			m.transitionNode(id, run.NodeCancelled)
		}
	}
}

func (m *runMachine) snapshot() run.Result {
	result := m.result
	result.Events = m.emitter.Snapshot()
	result.ProgressStats = m.emitter.Stats()
	result.PersistError = m.emitter.PersistError()
	result.Isolation = m.isolationResult()
	result.Nodes = make([]run.NodeResult, 0, len(m.ids))
	for _, id := range m.ids {
		result.Nodes = append(result.Nodes, *m.nodes[id])
	}
	m.resultRedactor.apply(&result)
	return result
}

func sortedPortValues(values map[string]graph.Value) []run.PortValue {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	result := make([]run.PortValue, 0, len(names))
	for _, name := range names {
		result = append(result, run.PortValue{Name: name, Value: values[name]})
	}
	return result
}

func copyValues(values map[string]graph.Value) map[string]graph.Value {
	copied := make(map[string]graph.Value, len(values))
	for name, value := range values {
		copied[name] = value
	}
	return copied
}

func validateNodeOutputs(graphID, nodeID string, declared map[string]graph.PortDefinition, values map[string]graph.Value) []graph.Diagnostic {
	var diagnostics []graph.Diagnostic
	graphID = graph.ShownName(graphID)
	names := make([]string, 0, len(declared))
	for name := range declared {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		port := declared[name]
		value, present := values[name]
		location := graph.DiagnosticLocation{NodeID: nodeID, Path: graph.MemberPath("nodes."+nodeID+".outputs", name)}
		if !present && port.Required {
			diagnostics = append(diagnostics, graph.Diagnostic{Severity: graph.SeverityError, Code: "E_NODE_OUTPUT_VALUE_MISSING", GraphID: graphID, Location: location, Message: fmt.Sprintf("required output %q on node %q has no value", graph.ShownName(name), nodeID), Suggestion: "return the declared output value"})
		} else if present && value.Type() != port.Type {
			diagnostics = append(diagnostics, graph.Diagnostic{Severity: graph.SeverityError, Code: "E_NODE_OUTPUT_VALUE_TYPE_MISMATCH", GraphID: graphID, Location: location, Message: fmt.Sprintf("output %q on node %q expects %s but received %s", graph.ShownName(name), nodeID, port.Type, value.Type()), Suggestion: "return a value with the declared type"})
		}
	}
	names = names[:0]
	for name := range values {
		if _, ok := declared[name]; !ok {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		diagnostics = append(diagnostics, undeclaredOutput(graphID, nodeID, name))
	}
	return diagnostics
}

//nolint:gocognit,gocyclo,funlen // legacy size, split in stage 3c of docs/audits/2026-11-16-clean-architecture-refactor-plan.md
func (m *runMachine) invoke(ctx context.Context, executor Executor, id string, node graph.NodeDefinition, resolved map[string]graph.Value, attemptID events.AttemptID, attemptNumber int, feedback *run.CorrectionFeedback, baseline *gitstate.Baseline, baselineError error, redactionTemplate *logRedactor) completedNode {
	nodeRunID := m.nodes[id].NodeRunID
	var outputs map[string]graph.Value
	var err error
	var evidence *events.NodeEvidencePayload
	var check *events.GateCheckPayload
	checkInvalid := false
	loopGate := node.Type == nodeTypeGate && m.definition.Nodes[id].Loop != nil
	runCtx := ctx
	ctx, settleDeadline, stopDeadline := m.withNodeDeadline(runCtx, id, node, attemptID)
	defer stopDeadline()
	var ignored run.CancelReason
	deadlineFired, stopping := false, false
	call := func(fn func() execOutcome) {
		var o execOutcome
		o, ignored = callBounded(ctx, m.limits.abandonBound(), func() execOutcome {
			o := fn()
			o.stopping = ctx.Err() != nil // as it returns, before anything else takes time
			return o
		})
		stopping = o.stopping || ignored != ""
		deadlineFired = settleDeadline()
		outputs, evidence, err = o.outputs, o.evidence, o.err
	}
	streaming, hasLogs := executor.(LogStreamingExecutor)
	observed, hasObserved := executor.(ObservedExecutor)
	if hasLogs || hasObserved {
		redactor := redactionTemplate.clone()
		logs := newShellLogTap(m.shellLogs, m.result.RunID, node.Type)
		output := newCheckOutputTap(runCtx, m.checkOutput, m.result.RunID)
		var logMu sync.Mutex
		closed := false
		emitLog := func(stream events.Stream, data []byte) {
			for len(data) > 0 {
				chunk := data
				if len(chunk) > maxEventLogChunk {
					chunk = chunk[:maxEventLogChunk]
				}
				m.appendEvent(events.Event{Type: events.LogChunk, NodeID: id, NodeRunID: nodeRunID, AttemptID: attemptID, Payload: events.LogChunkPayload{Stream: stream, Data: chunk}})
				data = data[len(chunk):]
			}
		}
		progress := newProgressRedactor(redactionTemplate, func(kind events.Type, payload events.Payload) {
			m.appendEvent(events.Event{Type: kind, NodeID: id, NodeRunID: nodeRunID, AttemptID: attemptID, Payload: payload})
		})
		observerProgress := func(kind events.Type, payload events.Payload) {
			logMu.Lock()
			defer logMu.Unlock()
			if !closed {
				progress.write(kind, payload)
			}
		}
		observer := func(stream string, data []byte) {
			if stream != string(events.Stdout) && stream != string(events.Stderr) {
				return
			}
			logMu.Lock()
			if closed {
				logMu.Unlock()
				return
			}
			redacted := redactor.Write(events.Stream(stream), data)
			logs.write(events.Stream(stream), redacted)
			emitLog(events.Stream(stream), redacted)
			logMu.Unlock()
		}
		observeCheck := func(p events.GateCheckPayload) {
			logMu.Lock()
			defer logMu.Unlock()
			if closed {
				return
			}
			if check != nil || p.Validate() != nil || p.CheckID != node.Config["check_id"] || string(p.Kind) != node.Config["kind"] || ((attemptID != "" || loopGate) && !checkScopeMatches(node, p)) {
				checkInvalid = true
				return
			}
			snapshot, valid := redactedCheck(p, progress.redact, redactionTemplate)
			if !valid {
				checkInvalid = true
				return
			}
			check = &snapshot
		}
		observeUsage := m.usageObserver(eventScope{nodeID: id, nodeRunID: nodeRunID, attemptID: attemptID}, node.Type, redactionTemplate)
		recordUsage := func(p events.UsageRecordedPayload) {
			logMu.Lock()
			defer logMu.Unlock()
			if !closed {
				observeUsage(p)
			}
		}
		recordViolation := func(refusal LaunchViolation) {
			logMu.Lock()
			defer logMu.Unlock()
			if !closed {
				m.recordLaunchViolation(eventScope{nodeID: id, nodeRunID: nodeRunID, attemptID: attemptID}, refusal, redactionTemplate)
			}
		}
		if hasObserved {
			call(func() execOutcome {
				o, ev, e := observed.ExecuteNodeObserved(ctx, id, node, resolved, ExecutionObservation{AttemptNumber: attemptNumber, LoopGate: loopGate, ScopeBaseline: baseline, ScopeBaselineError: baselineError, Feedback: run.CloneFeedback(feedback), Correlation: run.ExecutionCorrelation{RunID: m.result.RunID, NodeRunID: nodeRunID, AttemptID: attemptID}, Log: observer, Progress: observerProgress, Check: observeCheck, Usage: recordUsage, NewCheckCapture: func() *CheckCapture { return newCheckCapture(redactionTemplate) }, SecretEnv: m.secretEnvFor(id, node), Launch: m.launchFor(id, node, recordViolation), CheckRoot: m.checkRootFor(id, node), KeepCheckOutput: output.keeper()})
				return execOutcome{outputs: o, evidence: ev, err: e}
			})
		} else {
			call(func() execOutcome {
				o, e := streaming.ExecuteNodeWithLogs(ctx, id, node, resolved, observer)
				return execOutcome{outputs: o, err: e}
			})
		}
		logMu.Lock()
		for _, stream := range []events.Stream{events.Stdout, events.Stderr} {
			tail := redactor.Flush(stream)
			logs.write(stream, tail)
			emitLog(stream, tail)
		}
		progress.flush()
		closed = true
		logMu.Unlock()
		scope := eventScope{nodeID: id, nodeRunID: nodeRunID, attemptID: attemptID}
		m.recordArtifacts(scope, logs.finish(redactor.redacted))
		m.recordArtifacts(scope, output.finish())
	} else if correlated, ok := executor.(CorrelatedExecutor); ok {
		call(func() execOutcome {
			o, e := correlated.ExecuteNodeWithCorrelation(ctx, id, node, resolved, run.ExecutionCorrelation{RunID: m.result.RunID, NodeRunID: nodeRunID, AttemptID: attemptID})
			return execOutcome{outputs: o, err: e}
		})
	} else {
		call(func() execOutcome {
			o, e := executor.ExecuteNode(ctx, id, node, resolved)
			return execOutcome{outputs: o, err: e}
		})
	}
	abandoned := ignored != ""
	timedOut := err != nil && nodeTimedOut(runCtx, deadlineFired)
	m.reportCallEnd(id, attemptID, err, ignored, timedOut || runCtx.Err() != nil)
	if evidence != nil {
		evidence = redactedEvidence(*evidence, redactionTemplate)
	}
	return completedNode{id: id, attemptID: attemptID, outputs: outputs, evidence: evidence, check: check, checkInvalid: checkInvalid, err: err, timedOut: timedOut && !abandoned, shutdown: abandoned, interrupted: stopping && err != nil && check == nil && !checkInvalid, blocked: m.blockedLaunch(id, node, err, redactionTemplate)}
}
