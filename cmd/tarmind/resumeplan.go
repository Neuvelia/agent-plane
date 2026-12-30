package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/gitstate"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/yamlguard"
)

// resumedGraph is the graph file of the run as re-read now, never the copy in
// the run directory.
type resumedGraph struct {
	def         *graph.Definition
	bytes       []byte
	version     string
	diagnostics []graph.Diagnostic
}

// readGraphFile is readDefinitionBytes for a path that the launch manifest,
// which is untrusted, names: only a regular file is read, so that a pipe or a
// device cannot hold the command while it has the run lock. The open does not
// wait for a writer of a pipe.
func readGraphFile(ctx context.Context, path string) (*graph.Definition, []byte, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("read graph file %q: %w", path, err)
	}
	defer func() { _ = file.Close() }() // read-only: a close failure loses nothing
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("graph file %q is not a regular file", path)
	}
	data, err := io.ReadAll(cancellableReader{ctx, file})
	if err != nil {
		return nil, nil, fmt.Errorf("read graph file %q: %w", path, err)
	}
	def, err := yamlgraph.Parse(data)
	if err != nil {
		return nil, nil, unparsedGraph(path, err)
	}
	return def, data, nil
}

// unparsedGraph says where a graph file does not parse, and nothing of what it
// holds: the parser quotes keys, anchors and the start of values, and which of
// them are secret is not known for a file that cannot be read.
func unparsedGraph(path string, parse error) error {
	lines := yamlgraph.ErrorLines(parse)
	at := ""
	if len(lines) > 0 {
		at = " at line " + strings.Join(lines, ", ")
	}
	return fmt.Errorf("parse graph file %q: not a valid graph definition%s; the content is not shown here, run `tarmind graph validate` on the file to see why", path, at)
}

// cancellableReader stops a long read when its context ends.
type cancellableReader struct {
	ctx context.Context
	r   io.Reader
}

func (c cancellableReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// readResumedGraph validates a graph with the recorded version like `run` does.
// One with another version is left to the planner, which refuses it. The checks
// against the configured secrets are loadedResume.startChecks.
func readResumedGraph(ctx context.Context, launch restoredLaunch, recorded string) (resumedGraph, error) {
	def, data, err := readGraphFile(ctx, launch.manifest.GraphPath)
	if err != nil {
		return resumedGraph{}, unusableGraph(recorded, err)
	}
	version, err := graph.SemanticVersion(def, yamlgraph.Marshal)
	if err != nil { // the error could quote the file
		return resumedGraph{}, unusableGraph(recorded, errors.New("the graph has no version"))
	}
	read := resumedGraph{def: def, bytes: data, version: version}
	if version != recorded {
		return read, nil
	}
	validation := validateForRun(def)
	if validation.HasErrors() {
		return read, &invalidResumedGraph{diagnostics: validation.Diagnostics}
	}
	if _, compiled := graph.CompileBindings(def); !compiled.Valid() {
		return read, &invalidResumedGraph{diagnostics: compiled.Diagnostics}
	}
	read.diagnostics = validation.Diagnostics
	return read, nil
}

// refuseStoreConflict does not suggest to move the run: its nodes could write
// the store it is in.
func refuseStoreConflict(conflict storeConflict) error {
	return &resume.Refusal{Code: resume.CodeStoreInWorkspace, Nodes: conflict.nodes, Detail: "this run cannot be resumed; start a new one: " + conflict.message()}
}

// checkSnapshot requires the graph kept with the run (graph.yaml) to be the one
// its log records, like the graph file that was re-read.
func checkSnapshot(snapshot []byte, recorded string) error {
	def, err := yamlgraph.Parse(snapshot)
	if err == nil {
		var version string
		if version, err = graph.SemanticVersion(def, yamlgraph.Marshal); err == nil && version == recorded {
			return nil
		}
	}
	return &resume.Refusal{Code: resume.CodeGraphChanged, RecordedGraph: recorded, Detail: "the graph stored with the run (graph.yaml) is not the graph the log records"}
}

// needsNewRun is the hint for a run whose stored graph is no longer accepted:
// a graph that passes has another version, so no edit lets this run go on.
const needsNewRun = "this run cannot be resumed; start a new run with a corrected graph"

// checkStoredGraph refuses a run whose own graph (graph.yaml), of the recorded
// version, this program no longer accepts. Every other state of the stored graph
// is left to checkSnapshot. The graph is returned with a refusal, so that the
// values it names can be masked in the diagnostics.
func checkStoredGraph(snapshot []byte, recorded string) (resumedGraph, error) {
	def, err := yamlgraph.Parse(snapshot)
	var directive *yamlguard.TagDirectiveError
	if errors.As(err, &directive) {
		return resumedGraph{}, refused(fmt.Errorf("%s: the graph stored with the run holds a %%TAG directive, which is not accepted", needsNewRun))
	}
	if err != nil {
		return resumedGraph{}, nil
	}
	version, err := graph.SemanticVersion(def, yamlgraph.Marshal)
	if err != nil || version != recorded {
		return resumedGraph{}, nil
	}
	diagnostics := validateForRun(def).Diagnostics
	if !(graph.ValidationResult{Diagnostics: diagnostics}).HasErrors() {
		return resumedGraph{}, nil
	}
	for i := range diagnostics {
		if diagnostics[i].Severity == graph.SeverityError {
			diagnostics[i].Suggestion = needsNewRun
		}
	}
	return resumedGraph{def: def, bytes: snapshot, version: version}, &invalidResumedGraph{diagnostics: diagnostics, stored: true}
}

// withoutHeldSecret replaces the refusal of a graph that does not validate when
// the graph holds a configured secret: its diagnostics could quote the value,
// also in part.
func (g resumedGraph) withoutHeldSecret(err error, redactions []string) error {
	var invalid *invalidResumedGraph
	if errors.As(err, &invalid) && graphHoldsSecret(g.def, g.bytes, redactions) {
		return &heldSecretError{}
	}
	return err
}

// checkSecrets applies the two checks of `run` that compare the graph with the
// configured secrets.
func (g resumedGraph) checkSecrets(launch restoredLaunch) error {
	if len(launch.adapters.ids) > 0 {
		if err := requireRedactedAgentEnvironment(g.def, launch.redactNames, os.LookupEnv); err != nil {
			return &resumeUsageError{err: err, code: agentEnvironmentNotRedactedCode}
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

// startChecks guard what a started node is given, what is stored about it and
// the policy it runs under. A resume that only finishes the run skips them: it
// can close a run whose secret is gone (F3.3 open point 4).
func (l loadedResume) startChecks(storeDir string) error {
	if l.graph.version != l.log[0].GraphVersion {
		return nil // the planner refuses the changed graph
	}
	if conflict := findStoreConflict(storeDir, l.graph.def); conflict != nil {
		return refuseStoreConflict(*conflict)
	}
	if len(l.launch.unsetRedact) > 0 {
		err := fmt.Errorf("the run was started with --redact-env %q, which is not set; set it as for the run", l.launch.unsetRedact[0])
		return &resumeUsageError{err: err, code: redactionUnsetCode}
	}
	if err := permissions.CheckResumedMode(l.log, l.graph.def, l.launch.policyMode); err != nil {
		return refused(err)
	}
	return l.graph.checkSecrets(l.launch)
}

// onlyFinishes reports that the run is only to be finished, also when the
// planner refuses the flags given with it.
func onlyFinishes(log []events.Event, facts resume.Facts, planned resume.Plan, refusal error) bool {
	if refusal != nil {
		var err error
		if planned, err = resume.Build(log, facts, resume.Selection{}); err != nil {
			return false
		}
	}
	return planned.Finish.Ends()
}

// observeLeftovers asks Git what abandoned node runs of the retried nodes left
// outside their scope (F3.3-Q14) and adds it to facts. The workspaces of the
// graph are relative to the working directory, so nothing is asked unless the
// recorded one was entered and the graph is the recorded one; the planner
// refuses both cases first. unobserved says why Git could not be asked and
// counts only when the planner needs the answer.
func observeLeftovers(ctx context.Context, loaded loadedResume, retry []string, facts *resume.Facts) (unobserved, err error) {
	if !loaded.entered || loaded.graph.version != loaded.log[0].GraphVersion {
		return nil, nil
	}
	entries, err := resume.RetryLeftovers(loaded.log, loaded.graph.def, retry)
	if err != nil {
		return nil, err
	}
	facts.Leftovers, unobserved = gitstate.ObserveRetryLeftovers(ctx, loaded.graph.def, entries)
	return unobserved, nil
}

// resumeFacts is what the command observed, read-only, apart from Git.
func resumeFacts(loaded loadedResume, processes resume.ProcessFacts) resume.Facts {
	return resume.Facts{
		LockAcquired: true, Processes: processes, Manifest: true,
		Definition: loaded.graph.def, GraphVersion: loaded.graph.version,
		GraphInputs: loaded.launch.manifest.GraphInputs, ValueFiles: map[string]resume.ValueFileState{},
		RunLimit:  recordedRunLimit(loaded.graph.def, loaded.launch.manifest.RunTimeout),
		Workspace: loaded.entered,
		// A run without isolation has no integration ref; observeIntegration
		// reads that of an isolated one.
		Integration: resume.IntegrationRef{Observed: !usesIsolation(loaded.graph.def)},
		Redacted:    len(loaded.launch.manifest.RedactEnv) > 0,
	}
}
