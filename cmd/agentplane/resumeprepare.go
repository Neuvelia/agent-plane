package main

import (
	"context"
	"errors"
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
	if err != nil || !planned.plan.Finish.Ends() {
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
	l.graph, err = readResumedGraph(l.launch, l.log[0].GraphVersion)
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
	def, launch, out := loaded.graph.def, loaded.launch, r.output
	decisions, err := decisionProvider(def, nil, nil, stdinInteractive(), os.Stdin, out.stderr)
	if err != nil {
		return preparedRun{}, err
	}
	var supplied inputFlags
	for _, name := range slices.Sorted(maps.Keys(planned.inputs)) {
		supplied = append(supplied, name+"=")
	}
	composition := runComposition{
		graphPath: launch.manifest.GraphPath, def: def, redactions: launch.redactions,
		material: storedMaterial{graphBytes: loaded.graph.bytes, def: def, flags: supplied, values: planned.inputs},
		term:     launch.term, concurrency: launchConcurrency(loaded.log), decisions: decisions,
		policyMode: launch.policyMode, isolation: launch.isolation,
		recordValues: launch.manifest.RecordValues, recordDiffs: launch.manifest.RecordDiffs,
		keepShellLogs: launch.manifest.KeepShellLogs, resumable: true,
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
	resumption := runtime.Resumption{Log: loaded.log, Plan: planned.plan, Inputs: planned.inputs, Outputs: planned.outputs}
	job := runJob{
		options: opts, shown: shown, writer: writer, storeDir: r.storeDir, diagnostics: loaded.graph.diagnostics,
		executor: func(record processRecorders) runtime.Executor {
			return composeExecutor(def, &launch.adapters, launch.table, launch.term.policy(), record)
		},
		start: func(ctx context.Context, executor runtime.Executor, opts runtime.Options) (run.Result, error) {
			result, err := runtime.Resume(ctx, def, resumption, executor, opts)
			if err != nil && ctx.Err() != nil {
				err = &interruptedError{ctx.Err()} // nothing was appended
			}
			return result, err
		},
	}
	return preparedRun{output: out, job: job, plan: planned.plan, request: r}, nil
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
