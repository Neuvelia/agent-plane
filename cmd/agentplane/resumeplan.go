package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"agentplane/internal/adapter/yamlgraph"
	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/resume"
	"agentplane/internal/store"
)

// resumedGraph is the graph file of the run as re-read now, never the copy in
// the run directory.
type resumedGraph struct {
	def         *graph.Definition
	bytes       []byte
	version     string
	diagnostics []graph.Diagnostic
}

// readResumedGraph validates a graph with the recorded version like `run` does.
// One with another version is left to the planner, which refuses it.
func readResumedGraph(launch restoredLaunch, recorded string) (resumedGraph, error) {
	def, data, err := readDefinitionBytes(launch.manifest.GraphPath)
	if err != nil {
		return resumedGraph{}, unusableGraph(recorded, err)
	}
	version, err := graph.SemanticVersion(def, yamlgraph.Marshal)
	if err != nil {
		return resumedGraph{}, unusableGraph(recorded, err)
	}
	read := resumedGraph{def: def, bytes: data, version: version}
	if version != recorded {
		return read, nil
	}
	validation := validateForRun(def)
	if validation.HasErrors() {
		return read, &invalidResumedGraph{validation.Diagnostics}
	}
	if _, compiled := graph.CompileBindings(def); !compiled.Valid() {
		return read, &invalidResumedGraph{compiled.Diagnostics}
	}
	read.diagnostics = validation.Diagnostics
	return read, read.checkSecrets(launch)
}

// checkSecrets applies the two checks of `run` that compare the graph with the
// configured secrets.
func (g resumedGraph) checkSecrets(launch restoredLaunch) error {
	if len(launch.adapters.ids) > 0 {
		if err := requireRedactedAgentEnvironment(g.def, launch.manifest.RedactEnv, os.LookupEnv); err != nil {
			return &resumeUsageError{err}
		}
	}
	if graphHoldsSecret(g.def, g.bytes, launch.redactions) {
		return &heldSecretError{}
	}
	return nil
}

func unusableGraph(recorded string, err error) error {
	return &resume.Refusal{Code: resume.CodeGraphChanged, RecordedGraph: recorded, Detail: fmt.Sprintf("the graph file of the run cannot be used; restore the recorded graph to resume: %v", err)}
}

// precedence keeps the order of the refusals of FR2 for a problem found before
// the planner can be asked: a finished run, a live runner or orphan and a
// missing manifest come first.
func precedence(log []events.Event, processes resume.ProcessFacts, problem error) error {
	_, err := resume.Build(log, resume.Facts{LockAcquired: true, Processes: processes}, resume.Selection{})
	var refusal *resume.Refusal
	noManifest := errors.As(err, &refusal) && refusal.Code == resume.CodeValuesMissing
	if noManifest && !errors.Is(problem, store.ErrNoManifest) {
		return problem
	}
	return err
}

// plannedResume is a plan and the values it needs.
type plannedResume struct {
	plan    resume.Plan
	inputs  map[string]graph.Value
	outputs map[string]map[string]graph.Value
}

// planResume asks the planner without any value first. A plan that only
// finishes the run reads none; any other is refused with every value it needs,
// and exactly those are then read and verified.
func planResume(s store.Store, log []events.Event, facts resume.Facts, selection resume.Selection) (plannedResume, error) {
	planned := plannedResume{inputs: map[string]graph.Value{}, outputs: map[string]map[string]graph.Value{}}
	plan, err := resume.Build(log, facts, selection)
	var refusal *resume.Refusal
	if errors.As(err, &refusal) && refusal.Code == resume.CodeValuesMissing && len(refusal.Values) > 0 {
		if err := planned.read(s, string(log[0].RunID), refusal.Values, facts.ValueFiles); err != nil {
			return planned, err
		}
		plan, err = resume.Build(log, facts, selection)
	}
	planned.plan = plan
	return planned, err
}

func (p plannedResume) read(s store.Store, runID string, needed []resume.AffectedValue, states map[string]resume.ValueFileState) error {
	for _, want := range needed {
		if want.SHA256 == "" {
			continue // never recorded: the planner reports it as missing
		}
		value, state, err := s.ReadValue(runID, want.SHA256)
		if err != nil {
			return fmt.Errorf("read value file: %w", err)
		}
		states[want.SHA256] = state
		p.keep(want, value)
	}
	return nil
}

func (p plannedResume) keep(want resume.AffectedValue, value graph.Value) {
	if want.NodeID == "" {
		p.inputs[want.Port] = value
		return
	}
	if p.outputs[want.NodeID] == nil {
		p.outputs[want.NodeID] = map[string]graph.Value{}
	}
	p.outputs[want.NodeID][want.Port] = value
}

// recordedRunLimit is the effective run limit of the first process: the shorter
// of the graph limit and the recorded --run-timeout cap, nil without either. The
// runtime computes its own and refuses a plan that does not match it.
func recordedRunLimit(def *graph.Definition, timeoutCap time.Duration) *time.Duration {
	limit := timeoutCap
	if def.Limits != nil && def.Limits.RunTimeoutSeconds != nil {
		authored := time.Duration(*def.Limits.RunTimeoutSeconds) * time.Second
		if timeoutCap <= 0 || authored < timeoutCap {
			return &authored
		}
	}
	if limit <= 0 {
		return nil
	}
	return &limit
}

// launchConcurrency is the bound run_started records (ADR-0064).
func launchConcurrency(log []events.Event) int {
	if started, ok := log[0].Payload.(events.RunStartedPayload); ok && started.MaxConcurrency > 0 {
		return started.MaxConcurrency
	}
	return 1
}

// resumeFacts is what the command observed, read-only.
func resumeFacts(ctx context.Context, loaded loadedResume, processes resume.ProcessFacts, selection resume.Selection) (resume.Facts, error) {
	facts := resume.Facts{
		LockAcquired: true, Processes: processes, Manifest: true,
		Definition: loaded.graph.def, GraphVersion: loaded.graph.version,
		GraphInputs: loaded.launch.manifest.GraphInputs, ValueFiles: map[string]resume.ValueFileState{},
		RunLimit:  recordedRunLimit(loaded.graph.def, loaded.launch.manifest.RunTimeout),
		Workspace: loaded.entered,
		// A run without isolation has no integration ref. The ref of an isolated
		// one is not read: the runtime cannot resume it yet (T6).
		Integration: resume.IntegrationRef{Observed: !usesIsolation(loaded.graph.def)},
	}
	return facts, completeResumeFacts(ctx, loaded, selection, &facts)
}
