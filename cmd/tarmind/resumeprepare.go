package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/store"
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
	// extra are the warnings only this command gives.
	extra []cliWarning
}

// commandHost is the resume of `runs resume`: a one-shot process that moves to
// the recorded workspace and runs the adapter binaries its own flags name.
type commandHost struct {
	// given is the adapter choice of this command line.
	given adapterFlags
	// recorded is the adapter choice of the manifest, before settle.
	recorded adapterFlags
}

// settle replaces the recorded adapters: the manifest never names a binary that
// is started.
func (h *commandHost) settle(launch *restoredLaunch, _ []events.Event) {
	h.recorded = launch.adapters
	chosen := h.given
	chosen.table = launch.adapters.table
	launch.adapters = chosen
}

func (*commandHost) enter(workspace string) (func(), bool) { return enterWorkspace(workspace) }

func (*commandHost) checkStarting(ctx context.Context, starting *graph.Definition, launch restoredLaunch) error {
	if err := requireAdapterFlags(starting, launch.adapters); err != nil {
		return err
	}
	return checkAdapterBinaries(ctx, starting, launch.adapters)
}

// prepare checks every precondition under the run lock and composes the run. It
// appends nothing. leave restores the working directory and is never nil.
func (r resumeRequest) prepare(ctx context.Context, goos string, s store.Store, held *store.Reopening) (preparedRun, func(), error) {
	host := &commandHost{given: r.adapters}
	check := resumeCheck{host: host, store: s, held: held, selection: r.selection, goos: goos}
	checked, leave, err := check.run(ctx)
	if err != nil {
		return preparedRun{}, leave, err
	}
	if checked.planned.plan.Finish.Ends() {
		r.output = checked.loaded.maskedOutput(ctx, r.output)
	}
	prepared, err := r.compose(s, held, checked)
	prepared.extra = host.warnings()
	return prepared, leave, err
}

// load reads the manifest, restores the launch settings, enters the workspace
// and reads the graph file.
func (l *loadedResume) load(ctx context.Context, host resumeHost, s store.Store, record store.Record) (func(), error) {
	leave := func() {}
	manifest, err := s.ReadManifest(record.Summary.RunID)
	switch {
	case errors.Is(err, store.ErrNoManifest):
		return leave, err
	case err != nil:
		return leave, refused(err)
	}
	if l.launch, err = restoreLaunch(ctx, manifest); err != nil {
		return leave, err
	}
	host.settle(&l.launch, l.log)
	// A missing workspace only refuses a resume that starts a node.
	leave, l.entered = host.enter(l.launch.manifest.WorkspacePath)
	recorded := l.log[0].GraphVersion
	if l.graph, err = checkStoredGraph(record.Graph, recorded); err != nil {
		return leave, l.graph.withoutHeldSecret(err, l.launch.redactions)
	}
	l.graph, err = readResumedGraph(ctx, l.launch, recorded)
	err = l.graph.withoutHeldSecret(err, l.launch.redactions)
	if err == nil && l.graph.version == recorded {
		err = checkSnapshot(record.Graph, recorded)
	}
	return leave, err
}

// compose builds the runtime options like `run`, from the restored settings,
// and the writer that changes nothing before run_resumed.
func (r resumeRequest) compose(s store.Store, held *store.Reopening, checked checkedResume) (preparedRun, error) {
	loaded, planned, out := checked.loaded, checked.planned, r.output
	composition := resumedComposition(loaded, planned)
	var err error
	if composition.decisions, err = resumeDecisions(loaded.graph.def, out); err != nil {
		return preparedRun{}, err
	}
	opts, shown, err := composition.options(out)
	if err != nil {
		return preparedRun{}, refusedSetting(err)
	}
	writer := wireResume(s, held, loaded, &opts, &lockedWriter{w: out.stderr})
	launch := loaded.launch
	job := runJob{
		options: opts, shown: shown, writer: writer, storeDir: r.storeDir, diagnostics: loaded.graph.diagnostics,
		executor: func(record processRecorders) runtime.Executor {
			return composeExecutor(loaded.graph.def, &launch.adapters, launch.term.policy(), record)
		},
		start: resumeStart(loaded, planned, decidedByFlag),
	}
	return preparedRun{output: out, job: job, plan: planned.plan, request: r}, nil
}

// resumedComposition is the composition of the first process, without a
// decision provider. A resume that only finishes the run stores no new content,
// so it takes none of the flags that announce it.
func resumedComposition(loaded loadedResume, planned plannedResume) runComposition {
	def, launch := loaded.graph.def, loaded.launch
	var supplied inputFlags
	for _, name := range slices.Sorted(maps.Keys(planned.inputs)) {
		supplied = append(supplied, name+"=")
	}
	composition := runComposition{
		graphPath: launch.manifest.GraphPath, def: def, redactions: launch.redactions,
		material: storedMaterial{graphBytes: loaded.graph.bytes, def: def, flags: supplied, values: planned.inputs},
		term:     launch.term, concurrency: launchConcurrency(loaded.log),
		policyMode: launch.policyMode, isolation: launch.isolation, recordValues: launch.manifest.RecordValues,
	}
	if !planned.plan.Finish.Ends() {
		composition.recordDiffs, composition.keepShellLogs = launch.manifest.RecordDiffs, launch.manifest.KeepShellLogs
		composition.keepCheckOutput = launch.manifest.KeepCheckOutput
		composition.resumable = true
	}
	return composition
}

// resumeDecisions is the provider for the human nodes that --approve and
// --reject do not name: the prompt on a terminal, else none. The named ones are
// applied by the runtime from the plan.
func resumeDecisions(def *graph.Definition, out runOutput) (runtime.DecisionProvider, error) {
	return decisionProvider(def, nil, nil, stdinInteractive(), os.Stdin, out.stderr)
}

// resumeStart calls the runtime; comment is recorded with each decision given
// in advance.
func resumeStart(loaded loadedResume, planned plannedResume, comment string) func(context.Context, runtime.Executor, runtime.Options) (run.Result, error) {
	resumption := runtime.Resumption{Log: loaded.log, Plan: planned.plan, Inputs: planned.inputs, Outputs: planned.outputs, DecisionComment: comment}
	return func(ctx context.Context, executor runtime.Executor, opts runtime.Options) (run.Result, error) {
		result, err := runtime.Resume(ctx, loaded.graph.def, resumption, executor, opts)
		if err != nil && ctx.Err() != nil {
			return result, interruptedResume(ctx, resumption.Log[0].RunID, err)
		}
		var preflight *run.PreflightError
		if errors.As(err, &preflight) {
			suggestDecisionFlags(preflight.Diagnostics.Diagnostics)
		}
		return result, err
	}
}

// interruptedResume is err of a cancelled resume of the run id. Nothing was
// appended, except for a *runtime.ResumeStoppedError: then the log has
// run_resumed and, after a hangup, run_interrupted.
func interruptedResume(ctx context.Context, id events.RunID, err error) error {
	var stopped *runtime.ResumeStoppedError
	if errors.As(err, &stopped) {
		return &interruptedError{err: stopped, resumed: id}
	}
	return &interruptedError{err: ctx.Err()}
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
