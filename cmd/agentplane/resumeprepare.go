package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"

	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/resume"
	"agentplane/internal/domain/run"
	"agentplane/internal/runtime"
	"agentplane/internal/store"
)

// loadedResume is what the run's manifest and graph file give.
type loadedResume struct {
	log     []events.Event
	launch  restoredLaunch
	graph   resumedGraph
	entered bool // the workspace is the working directory
}

// preparedRun is a planned resume with its composed job.
type preparedRun struct {
	output  runOutput
	job     runJob
	plan    resume.Plan
	request resumeRequest
}

// prepare checks every precondition under the run lock and composes the run. It
// appends nothing. leave restores the working directory and is never nil.
func (r resumeRequest) prepare(ctx context.Context, goos string, s store.Store, held *store.Reopening) (preparedRun, func(), error) {
	leave := func() {}
	reporter := newProcessReporter(s)
	reporter.goos = goos
	processes, err := resumeProcessFacts(ctx, reporter, held, commandProcessGroups)
	if err != nil {
		return preparedRun{}, leave, err
	}
	loaded := loadedResume{log: held.Record.Events}
	leave, err = loaded.load(ctx, s, r.runID)
	if err != nil {
		return preparedRun{}, leave, precedence(loaded.log, processes, err)
	}
	planned, err := r.plan(ctx, s, loaded, processes)
	if err != nil {
		return preparedRun{}, leave, err
	}
	if planned.plan.Finish.Ends() {
		r.output = loaded.maskedOutput(ctx, r.output)
	} else {
		remaining := slices.Concat(planned.plan.Pending, planned.plan.Retried)
		if err := checkAdapterBinaries(ctx, loaded.graph.def, remaining, loaded.launch.adapters); err != nil {
			return preparedRun{}, leave, err
		}
	}
	prepared, err := r.compose(s, held, loaded, planned)
	return prepared, leave, err
}

// plan asks the planner and applies the start checks unless the run is only to
// be finished, a refusal of the planner included.
func (r resumeRequest) plan(ctx context.Context, s store.Store, loaded loadedResume, processes resume.ProcessFacts) (plannedResume, error) {
	facts := resumeFacts(loaded, processes)
	unobserved, err := observeLeftovers(ctx, loaded, r.selection.Retry, &facts)
	if err != nil {
		return plannedResume{}, precedence(loaded.log, processes, err)
	}
	planned, err := planResume(s, loaded.log, facts, r.selection)
	if !onlyFinishes(loaded.log, facts, planned.plan, err) {
		if problem := loaded.startChecks(); problem != nil {
			return planned, precedence(loaded.log, processes, problem)
		}
	}
	if err != nil {
		return planned, loaded.plannerFailure(ctx, isolatedRefusal(loaded, err), unobserved)
	}
	planned.plan.Warnings = loaded.maskedWarnings(ctx, planned.plan.Warnings)
	return planned, nil
}

// load reads the manifest, restores the launch settings, enters the workspace
// and reads the graph file.
func (l *loadedResume) load(ctx context.Context, s store.Store, runID string) (func(), error) {
	leave := func() {}
	manifest, err := s.ReadManifest(runID)
	switch {
	case errors.Is(err, store.ErrNoManifest):
		return leave, err
	case err != nil:
		return leave, refused(err)
	}
	if l.launch, err = restoreLaunch(ctx, manifest); err != nil {
		return leave, err
	}
	// A missing workspace only refuses a resume that starts a node.
	leave, l.entered = enterWorkspace(manifest.WorkspacePath)
	l.graph, err = readResumedGraph(ctx, l.launch, l.log[0].GraphVersion)
	return leave, err
}

// isolatedRefusal replaces the refusal for the integration ref, which was not
// read, by what is true: the runtime cannot resume isolated nodes yet.
func isolatedRefusal(loaded loadedResume, err error) error {
	var refusal *resume.Refusal
	if !loaded.entered || !usesIsolation(loaded.graph.def) || !errors.As(err, &refusal) || refusal.Code != resume.CodeWorkspaceMissing {
		return err
	}
	var nodes []string
	for _, id := range slices.Sorted(maps.Keys(loaded.graph.def.Nodes)) {
		single := &graph.Definition{Nodes: map[string]graph.NodeDefinition{id: loaded.graph.def.Nodes[id]}}
		if usesIsolation(single) {
			nodes = append(nodes, id)
		}
	}
	return &runtime.ResumeUnsupportedError{Limit: runtime.ResumeIsolated, Nodes: nodes}
}

// compose builds the runtime options like `run`, from the restored settings,
// and the writer that changes nothing before run_resumed.
func (r resumeRequest) compose(s store.Store, held *store.Reopening, loaded loadedResume, planned plannedResume) (preparedRun, error) {
	launch, out := loaded.launch, r.output
	composition, err := resumedComposition(loaded, planned, out)
	if err != nil {
		return preparedRun{}, err
	}
	opts, shown, err := composition.options(out)
	if err != nil {
		return preparedRun{}, refusedSetting(err)
	}
	writer := held.DeferredWriter()
	opts.Persist = writer.Append
	opts.AcceptedValues = warningValues{values: writer, warnings: out.stderr}
	if launch.manifest.KeepShellLogs {
		opts.ShellLogs = newShellLogStore(s, out.stderr)
	}
	job := runJob{
		options: opts, shown: shown, writer: writer, storeDir: r.storeDir, diagnostics: loaded.graph.diagnostics,
		executor: func(record processRecorders) runtime.Executor {
			return composeExecutor(loaded.graph.def, &launch.adapters, launch.table, launch.term.policy(), record)
		},
		start: resumeStart(loaded, planned),
	}
	return preparedRun{output: out, job: job, plan: planned.plan, request: r}, nil
}

// resumedComposition is the composition of the first process. A resume that
// only finishes the run stores no new content, so it takes none of the flags
// that announce it.
func resumedComposition(loaded loadedResume, planned plannedResume, out runOutput) (runComposition, error) {
	def, launch := loaded.graph.def, loaded.launch
	decisions, err := resumeDecisions(def, out)
	if err != nil {
		return runComposition{}, err
	}
	var supplied inputFlags
	for _, name := range slices.Sorted(maps.Keys(planned.inputs)) {
		supplied = append(supplied, name+"=")
	}
	composition := runComposition{
		graphPath: launch.manifest.GraphPath, def: def, redactions: launch.redactions,
		material: storedMaterial{graphBytes: loaded.graph.bytes, def: def, flags: supplied, values: planned.inputs},
		term:     launch.term, concurrency: launchConcurrency(loaded.log), decisions: decisions,
		policyMode: launch.policyMode, isolation: launch.isolation, recordValues: launch.manifest.RecordValues,
	}
	if !planned.plan.Finish.Ends() {
		composition.recordDiffs, composition.keepShellLogs = launch.manifest.RecordDiffs, launch.manifest.KeepShellLogs
		composition.resumable = true
	}
	return composition, nil
}

// resumeDecisions is the provider for the human nodes that --approve and
// --reject do not name: the prompt on a terminal, else none. The named ones are
// applied by the runtime from the plan.
func resumeDecisions(def *graph.Definition, out runOutput) (runtime.DecisionProvider, error) {
	return decisionProvider(def, nil, nil, stdinInteractive(), os.Stdin, out.stderr)
}

// resumeStart calls the runtime and words what it refuses for this command.
func resumeStart(loaded loadedResume, planned plannedResume) func(context.Context, runtime.Executor, runtime.Options) (run.Result, error) {
	resumption := runtime.Resumption{Log: loaded.log, Plan: planned.plan, Inputs: planned.inputs, Outputs: planned.outputs, DecisionComment: decidedByFlag}
	return func(ctx context.Context, executor runtime.Executor, opts runtime.Options) (run.Result, error) {
		result, err := runtime.Resume(ctx, loaded.graph.def, resumption, executor, opts)
		if err != nil && ctx.Err() != nil {
			return result, &interruptedError{ctx.Err()} // nothing was appended
		}
		var preflight *run.PreflightError
		if errors.As(err, &preflight) {
			suggestDecisionFlags(preflight.Diagnostics.Diagnostics)
		}
		return result, err
	}
}

// suggestDecisionFlags words each human node that no one can answer: what it
// needs, and the flags of this command that give it.
func suggestDecisionFlags(diagnostics []graph.Diagnostic) {
	for i, diagnostic := range diagnostics {
		if diagnostic.Code == "E_HUMAN_NO_PROVIDER" {
			node := shellQuote(diagnostic.Location.NodeID)
			diagnostics[i].Message = fmt.Sprintf("node %q needs a decision and nothing here can ask for one", diagnostic.Location.NodeID)
			diagnostics[i].Suggestion = "repeat the command with --approve " + node + " or --reject " + node + ", or in an interactive terminal"
		}
	}
}

// execute tells the operator what the plan says and runs it.
func (p preparedRun) execute(ctx context.Context) int {
	warnings := resumeWarnings(p.plan, p.request.selection)
	p.output.decorate = func(document *cliDocument) {
		document.RunID, document.Warnings = events.RunID(p.request.runID), &warnings
	}
	if err := announceWarnings(p.output, warnings, p.job.diagnostics); err != nil {
		return presentationError(err, p.output.stderr)
	}
	return p.output.execute(ctx, p.job)
}
