package main

import (
	"context"
	"slices"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/store"
)

// What `runs resume` and POST /runs/{id}/resume share: the preconditions of
// F3.3 FR2, checked under the run lock before anything is appended, and the
// wiring of the reopened run. What depends on the process that resumes is its
// resumeHost.

// resumeHost is what a resume takes from the process that executes it: the
// command executes one run and owns its process, `serve` executes many.
type resumeHost interface {
	// settle gives the settings restored from the manifest the limits of this
	// process. log is the run's recorded event list.
	settle(launch *restoredLaunch, log []events.Event)
	// enter makes workspace the directory relative paths start from. entered is
	// false when it cannot; leave undoes it and is never nil.
	enter(workspace string) (leave func(), entered bool)
	// checkStarting refuses what the nodes this resume starts cannot run with.
	// starting holds only those nodes.
	checkStarting(ctx context.Context, starting *graph.Definition, launch restoredLaunch) error
}

// resumeCheck is one resume to be checked.
type resumeCheck struct {
	host      resumeHost
	store     store.Store
	held      *store.Reopening
	selection resume.Selection
	// goos is the platform, which decides what a process record can say.
	goos string
}

// checkedResume is a resume that passed: what was read and what to do.
type checkedResume struct {
	loaded  loadedResume
	planned plannedResume
}

// run checks every precondition and appends nothing. leave undoes what the host
// entered and is never nil. A refusal keeps what was loaded until then.
func (c resumeCheck) run(ctx context.Context) (checkedResume, func(), error) {
	leave := func() {}
	reporter := newProcessReporter(c.store)
	reporter.goos = c.goos
	processes, err := resumeProcessFacts(ctx, reporter, c.held, commandProcessGroups)
	if err != nil {
		return checkedResume{}, leave, err
	}
	checked := checkedResume{loaded: loadedResume{log: c.held.Record.Events}}
	leave, err = checked.loaded.load(ctx, c.host, c.store, c.held.Record)
	if err != nil {
		return checked, leave, precedence(checked.loaded.log, processes, err)
	}
	checked.planned, err = c.plan(ctx, checked.loaded, processes)
	if err != nil || checked.planned.plan.Finish.Ends() {
		return checked, leave, err
	}
	remaining := slices.Concat(checked.planned.plan.Pending, checked.planned.plan.Retried)
	starting := startingDefinition(checked.loaded.graph.def, remaining)
	return checked, leave, c.host.checkStarting(ctx, starting, checked.loaded.launch)
}

// startingDefinition holds the nodes of def that remaining names.
func startingDefinition(def *graph.Definition, remaining []string) *graph.Definition {
	starting := &graph.Definition{Nodes: map[string]graph.NodeDefinition{}}
	for _, id := range remaining {
		starting.Nodes[id] = def.Nodes[id]
	}
	return starting
}

// plan asks the planner and applies the start checks unless the run is only to
// be finished, a refusal of the planner included.
func (c resumeCheck) plan(ctx context.Context, loaded loadedResume, processes resume.ProcessFacts) (plannedResume, error) {
	facts := resumeFacts(loaded, processes)
	unobserved, err := observeLeftovers(ctx, loaded, c.selection.Retry, &facts)
	if err != nil {
		return plannedResume{}, precedence(loaded.log, processes, err)
	}
	observeIntegration(ctx, loaded, &facts)
	observeWorktrees(ctx, loaded, &facts)
	planned, err := planResume(c.store, loaded.log, facts, c.selection)
	if !onlyFinishes(loaded.log, facts, planned.plan, err) {
		if problem := loaded.startChecks(c.store.Dir); problem != nil {
			return planned, precedence(loaded.log, processes, problem)
		}
	}
	if err != nil {
		return planned, loaded.plannerFailure(ctx, err, unobserved)
	}
	planned.plan.Warnings = loaded.maskedWarnings(ctx, planned.plan.Warnings)
	return planned, nil
}

// wireResume makes opts append to the held run through a writer that changes
// nothing before run_resumed (F3.3 FR2), and keeps what the run kept.
func wireResume(s store.Store, held *store.Reopening, loaded loadedResume, opts *runtime.Options, warnings *lockedWriter) *store.DeferredWriter {
	writer := held.DeferredWriter()
	opts.Persist = writer.Append
	opts.AcceptedValues = warningValues{values: writer, warnings: warnings}
	configureArtifacts(opts, s, artifactWarnings(loaded.launch.manifest.KeepShellLogs, warnings), artifactWarnings(loaded.launch.manifest.KeepCheckOutput, warnings))
	return writer
}
