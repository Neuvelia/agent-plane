package runtime

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/resume"
	"agentplane/internal/domain/run"
)

// Resumption is an interrupted run as its caller read it (F3.3, ADR-0070). The
// runtime reads no store: the caller holds the run lock from reading Log until
// Resume returns, and Options.Persist appends to that log.
type Resumption struct {
	// Log is the complete recorded event list of the run.
	Log []events.Event
	// Plan is what resume.Build made of Log.
	Plan resume.Plan
	// Inputs are the recorded graph input values of the run.
	Inputs map[string]graph.Value
	// Outputs holds the recorded output values of kept nodes by node ID and
	// port: at least every port that a remaining node or a graph output reads.
	// A plan that only finishes the run reads neither Inputs nor Outputs.
	Outputs map[string]map[string]graph.Value
}

// ResumeLimit names what Resume cannot execute yet.
type ResumeLimit string

const (
	// ResumeIsolated means the graph has a node with isolation: worktree (F3.3 T6).
	ResumeIsolated ResumeLimit = "isolated_nodes"
	// ResumeWaiting means a human node waits for a decision and the plan does not
	// only finish the run (F3.3 T5).
	ResumeWaiting ResumeLimit = "waiting_nodes"
	// ResumeDecided means the plan carries a decision given in advance
	// (F3.3-Q10), which nothing would apply yet (F3.3 T5).
	ResumeDecided ResumeLimit = "decided_nodes"
)

// ResumeUnsupportedError reports a run that this build cannot resume yet.
// Nothing was appended.
type ResumeUnsupportedError struct {
	Limit ResumeLimit
	// Nodes are the affected nodes, sorted.
	Nodes []string
}

func (e *ResumeUnsupportedError) Error() string {
	what := "isolation: worktree nodes"
	switch e.Limit {
	case ResumeWaiting:
		what = "waiting human nodes"
	case ResumeDecided:
		what = "decisions given in advance"
	}
	return fmt.Sprintf("resuming a run with %s is not supported yet: %s", what, strings.Join(e.Nodes, ", "))
}

// unknownRuntimeVersion is recorded when the run metadata names no version:
// run_resumed requires one.
const unknownRuntimeVersion = "unknown"

// Resume continues the interrupted run of resumption under its run ID and
// returns the result of the whole run; Result.Events and Result.Transitions
// hold only what this process appended. A non-nil error means nothing was
// appended. Options.Persist and Options.AcceptedValues are required, and
// Options.TimeLimits must be those of the first process: the run limit that is
// armed is Plan.Remaining.
func Resume(ctx context.Context, definition *graph.Definition, resumption Resumption, executor Executor, options Options) (run.Result, error) {
	resumed, err := checkResumption(ctx, definition, resumption, options)
	if err != nil {
		return run.Result{}, err
	}
	if resumption.Plan.Finish.Ends() {
		return resumed.finishOnly(ctx)
	}
	return resumed.execute(ctx, executor)
}

// resumedRun is a checked Resumption.
type resumedRun struct {
	Resumption
	definition *graph.Definition
	options    Options
	recorded   resume.Recorded
	identity   run.Result
}

// checkResumption refuses a resumption whose parts do not belong together or
// that cannot be executed yet.
func checkResumption(ctx context.Context, definition *graph.Definition, r Resumption, options Options) (resumedRun, error) {
	if ctx == nil || definition == nil {
		return resumedRun{}, errors.New("resume: context and graph definition are required")
	}
	if options.Persist == nil || options.AcceptedValues == nil {
		return resumedRun{}, errors.New("runtime options: a resume requires Persist and AcceptedValues")
	}
	version, err := runVersion(definition, options)
	if err != nil {
		return resumedRun{}, err
	}
	recorded, err := resume.Check(r.Log, definition, r.Plan, runLimit(definition, options))
	if err != nil {
		return resumedRun{}, fmt.Errorf("resume: %w", err)
	}
	if r.Log[0].GraphVersion != version || r.Log[0].GraphID != definition.ID {
		return resumedRun{}, errors.New("resume: the graph definition is not the one the log records")
	}
	if err := checkResumeSupported(definition, r.Plan); err != nil {
		return resumedRun{}, err
	}
	identity := run.Result{GraphID: definition.ID, GraphVersion: version, RunID: r.Log[0].RunID, State: run.RunRunning}
	return resumedRun{Resumption: r, definition: definition, options: options, recorded: recorded, identity: identity}, nil
}

func checkResumeSupported(definition *graph.Definition, plan resume.Plan) error {
	isolated, err := isolatedNodes(definition)
	if err != nil {
		return err
	}
	if len(isolated) > 0 {
		return &ResumeUnsupportedError{Limit: ResumeIsolated, Nodes: sortedKeys(isolated)}
	}
	if !plan.Finish.Ends() && len(plan.Waiting) > 0 {
		return &ResumeUnsupportedError{Limit: ResumeWaiting, Nodes: slices.Clone(plan.Waiting)}
	}
	if len(plan.Decisions) > 0 { // empty when the plan only finishes the run
		nodes := make([]string, len(plan.Decisions))
		for i, decision := range plan.Decisions {
			nodes[i] = decision.NodeID
		}
		return &ResumeUnsupportedError{Limit: ResumeDecided, Nodes: nodes}
	}
	return nil
}

// runLimit is the run limit of options as the planner takes it: nil for none.
func runLimit(definition *graph.Definition, options Options) *time.Duration {
	limit, limited := options.TimeLimits.runTimeout(definition)
	if !limited {
		return nil
	}
	return &limit
}

// execute runs the remaining nodes.
func (r resumedRun) execute(ctx context.Context, executor Executor) (run.Result, error) {
	limit := r.deadline()
	// A node can end unsuccessfully without a failed node or a run cancel when
	// the log lost events, or when the run context was cancelled without a typed
	// cause, which records no cancel_requested. Running its siblings would guess.
	if len(r.Plan.Settled) > 0 {
		return run.Result{}, errors.New("resume: a node was skipped or cancelled without a recorded cause")
	}
	if err := r.checkOutputValues(); err != nil {
		return run.Result{}, err
	}
	prepared, err := preflight(ctx, preflightRequest{definition: r.definition, inputs: r.Inputs, executor: executor, options: r.options, bind: r.bind})
	if err != nil {
		return run.Result{}, err
	}
	defer prepared.diffs.close()
	if err := prepared.policy.announce(r.options.Policy.Report); err != nil {
		return run.Result{}, err
	}
	runCtx, cancelRun := runContext(ctx, limit, r.options.CancelHandle)
	defer cancelRun(nil)
	prepared.runCtx, prepared.cancelRun = runCtx, cancelRun
	s, err := r.start(ctx, executor, prepared)
	if err != nil {
		return run.Result{}, err
	}
	return s.execute(runCtx, limit), nil
}

// deadline is what is left of the run limit, none without a limit. resume.Check
// has tied it to the limit, and a plan that starts nodes has some left.
func (r resumedRun) deadline() runDeadline {
	if r.Plan.Remaining == nil {
		return 0
	}
	return runDeadline(*r.Plan.Remaining)
}

// checkOutputValues checks the restored outputs: only declared ports of kept
// nodes with their declared types, and every value that will be read.
func (r resumedRun) checkOutputValues() error {
	for id, ports := range r.Outputs {
		if !slices.Contains(r.Plan.Kept, id) {
			return errors.New("resume: output values are given for a node that is not kept")
		}
		for name, value := range ports {
			declared, ok := r.definition.Nodes[id].Outputs[name]
			if !ok || declared.Type != value.Type() {
				return fmt.Errorf("resume: node %q has a value that does not match its declared outputs", id)
			}
		}
	}
	sources, err := r.readSources()
	if err != nil {
		return err
	}
	for _, source := range sources {
		if _, ok := r.Outputs[source.NodeID][source.Port]; !ok && slices.Contains(r.Plan.Kept, source.NodeID) {
			return fmt.Errorf("resume: no value for output %q of kept node %q", source.Port, source.NodeID)
		}
	}
	return nil
}

// readSources lists what the remaining nodes and the graph outputs read.
func (r resumedRun) readSources() ([]graph.ValueSource, error) {
	bindings, compiled := graph.CompileBindings(r.definition)
	if !compiled.Valid() {
		return nil, &run.PreflightError{Diagnostics: compiled}
	}
	return bindings.ReadSources(slices.Concat(r.Plan.Pending, r.Plan.Uncertain))
}

// bind is compileRunBindings for a resume: an input that only kept nodes read
// is not needed again (F3.3 FR2), so it may be absent.
func (r resumedRun) bind(definition *graph.Definition, inputs map[string]graph.Value) (*graph.BindingPlan, map[string]graph.Value, error) {
	sources, err := r.readSources()
	if err != nil {
		return nil, nil, err
	}
	read := map[string]bool{}
	for _, source := range sources {
		if source.NodeID == "" && source.Required {
			read[source.Port] = true
		}
	}
	needed := *definition
	needed.Inputs = make(map[string]graph.InputDefinition, len(definition.Inputs))
	for name, input := range definition.Inputs {
		if _, supplied := inputs[name]; !supplied && !read[name] {
			input.Required = false
		}
		needed.Inputs[name] = input
	}
	return compileRunBindings(&needed, inputs)
}

// start appends run_resumed, the first event of this process, and gives the
// machine the state a live run would hold at this point.
func (r resumedRun) start(ctx context.Context, executor Executor, prepared runPreparation) (schedule, error) {
	m, err := r.machine(ctx)
	if err != nil {
		return schedule{}, err
	}
	m.ctx, m.cancelRun = prepared.runCtx, prepared.cancelRun
	m.cancelMu.Lock()
	r.options.CancelHandle.attach(m)
	m.recordResumed(r.Plan)
	m.configure(r.definition, r.options, prepared)
	m.chargeRecorded(r.Log)
	m.recordGraphInputs(r.unrecordedInputs(prepared.graphInputs))
	m.cancelMu.Unlock()
	dependencies, err := m.enroll(ctx, r.definition, prepared)
	if err != nil {
		return schedule{}, err
	}
	return schedule{machine: m, executor: executor, definition: r.definition, prepared: prepared, dependencies: dependencies}, nil
}

// unrecordedInputs picks the graph inputs whose value_recorded the log lacks
// because it ended before them. A live run records them directly after
// run_started, so a log with any other fact of the run has them all, or was
// written without recording values.
func (r resumedRun) unrecordedInputs(bound map[string]graph.Value) map[string]graph.Value {
	recorded := map[string]bool{}
	for _, e := range r.Log[1:] {
		switch p := e.Payload.(type) {
		case events.ValueRecordedPayload:
			if e.NodeID != "" {
				return nil
			}
			recorded[p.Port] = true
		case events.RunResumedPayload:
		default:
			return nil
		}
	}
	missing := map[string]graph.Value{}
	for name, value := range bound {
		if !recorded[events.GraphInputPortPrefix+name] {
			missing[name] = value
		}
	}
	return missing
}

// machine builds the run's machine with the ended nodes restored from the log.
// Pending and retried nodes keep the new node-run IDs of buildRunMachine.
func (r resumedRun) machine(ctx context.Context) (*runMachine, error) {
	m, err := buildRunMachine(ctx, r.definition, r.options, r.identity)
	if err != nil {
		return nil, err
	}
	m.emitter.Continue(r.Log)
	for _, id := range r.Plan.Kept {
		m.restoreKept(id, r.definition, r.recorded.Nodes[id], r.Outputs[id])
	}
	for _, settled := range r.Plan.Settled {
		m.restoreSettled(settled.NodeID, r.recorded.Nodes[settled.NodeID])
	}
	for _, e := range r.Log {
		// Only accepted node runs are read. What an abandoned node run of a
		// retried node recorded is not inherited, so what it changed or violated
		// does not raise a later approval level (known limit, F3.3-Q14).
		if node := m.nodes[e.NodeID]; node != nil && node.State == run.NodeSucceeded && node.NodeRunID == e.NodeRunID {
			m.facts.observe(e)
		}
	}
	return m, nil
}

func (m *runMachine) restoreKept(id string, definition *graph.Definition, recorded resume.RecordedNode, values map[string]graph.Value) {
	node := m.nodes[id]
	node.NodeRunID, node.State = recorded.NodeRunID, run.NodeSucceeded
	m.outputs[id] = copyValues(values)
	node.Outputs = sortedPortValues(values)
	if !slices.Contains(definition.Units, id) || recorded.AcceptedAttempt == "" {
		return
	}
	node.AcceptedAttemptID = recorded.AcceptedAttempt
	for i := range node.Outputs {
		node.Outputs[i].Provenance = &run.AcceptedProvenance{RunID: m.result.RunID, NodeRunID: recorded.NodeRunID, AttemptID: recorded.AcceptedAttempt, Port: node.Outputs[i].Name}
	}
}

func (m *runMachine) restoreSettled(id string, recorded resume.RecordedNode) {
	node := m.nodes[id]
	node.NodeRunID, node.State, node.Reason = recorded.NodeRunID, recorded.State, recorded.Reason
	switch recorded.State {
	case run.NodeSkipped:
		node.SkipReason = "run_failed"
	case run.NodeFailed:
		node.Failure = &run.Failure{NodeID: id, Kind: recorded.FailureKind, Err: recordedFailure{codes: recorded.DiagnosticCodes}}
	}
}

// recordedFailure stands for the cause of a failure that the earlier process
// saw: the log keeps only its kind and codes.
type recordedFailure struct{ codes []string }

func (e recordedFailure) Error() string {
	if len(e.codes) == 0 {
		return "failed before the run was interrupted"
	}
	return "failed before the run was interrupted: " + strings.Join(e.codes, ", ")
}

// recordResumed appends run_resumed. run_finished measures the time spent
// running, so the start moves back by what the earlier processes ran.
func (m *runMachine) recordResumed(plan resume.Plan) {
	version := m.metadata.RuntimeVersion
	if version == "" {
		version = unknownRuntimeVersion
	}
	recorded := m.appendEvent(events.Event{Type: events.RunResumed, Payload: events.RunResumedPayload{
		RuntimeVersion: version, Kept: plan.Kept, Pending: plan.Pending,
		Uncertain: plan.Uncertain, Retried: plan.Retried, Waiting: plan.Waiting,
	}.Clone()})
	m.startedAt = recorded.Timestamp.Add(-plan.Elapsed)
}

// chargeRecorded takes what the earlier processes recorded out of the per-run
// budgets of recorded values and attempt diffs.
func (m *runMachine) chargeRecorded(log []events.Event) {
	for _, e := range log {
		switch p := e.Payload.(type) {
		case events.ValueRecordedPayload:
			if m.values != nil && p.Value != nil {
				m.values.budget = max(m.values.budget-len(*p.Value), 0)
			}
		case events.AttemptDiffPayload:
			if m.diffs != nil && p.Path != "" {
				m.diffs.budget = max(m.diffs.budget-len(p.Patch), 0)
			}
		}
	}
}
