package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/proctree"
	agentruntime "github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// F3.3 T4b-1: the runtime entry over a real run and a real store, with the parts
// composed by the test. A crash is a log cut after a chosen event.

// resumeDoc is a -> b -> d with an independent node c. Every node appends to a
// counter file of its own and prints what it read followed by its name.
const resumeDoc = `schema_version: 0
id: resume-runtime
inputs: {job: {type: string}}
nodes:
  a: &node
    type: shell
    inputs: {in: {type: string, required: true}}
    config: {command: /bin/sh, args: ["-c", "echo ran >> @DIR@/a; printf '%s>a' \"$IN\""], input_env: {in: IN}}
    outputs: {stdout: {type: string, required: true}}
  b:
    type: shell
    inputs: {in: {type: string, required: true}}
    config: {command: /bin/sh, args: ["-c", "echo ran >> @DIR@/b; printf '%s>b' \"$IN\""], input_env: {in: IN}}
    outputs: {stdout: {type: string, required: true}}
  c:
    type: shell
    config: {command: /bin/sh, args: ["-c", "echo ran >> @DIR@/c; printf c"]}
    outputs: {stdout: {type: string, required: true}}
  d:
    type: shell
    inputs: {in: {type: string, required: true}}
    config: {command: /bin/sh, args: ["-c", "echo ran >> @DIR@/d; printf '%s>d' \"$IN\"@EXIT@"], input_env: {in: IN}}
    outputs: {stdout: {type: string, required: true}}
graph_input_bindings: [{from: inputs.job, to: a.inputs.in}]
edges:
  - {from: a.outputs.stdout, to: b.inputs.in}
  - {from: b.outputs.stdout, to: d.inputs.in}
outputs: {last: {from: d.outputs.stdout}}
`

// resumableStored runs resumeDoc with --resumable and returns the store, the
// counter directory and the run ID. exit is appended to the script of d.
func resumableStored(t *testing.T, exit string, wantCode int) (store.Store, string, string) {
	t.Helper()
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	work, dir := t.TempDir(), t.TempDir()
	path := filepath.Join(work, "graph.yaml")
	doc := strings.NewReplacer("@DIR@", work, "@EXIT@", exit).Replace(resumeDoc)
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errout := cli(t, "run", path, "--store-dir", dir, "--resumable", "--max-concurrency", "2", "--input", "job=j")
	if code != wantCode {
		t.Fatalf("code=%d stdout=%s stderr=%s", code, out, errout)
	}
	runID, _ := onlyRun(t, dir)
	return store.Store{Dir: dir}, work, runID
}

// cutLog drops every event after the first one of kind for node, and with
// include false that event too.
func cutLog(t *testing.T, s store.Store, runID string, kind events.Type, node string) {
	t.Helper()
	record, err := s.Read(runID)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(record.Events, func(e events.Event) bool { return e.Type == kind && e.NodeID == node })
	if i < 0 {
		t.Fatalf("no %s for %q", kind, node)
	}
	path := filepath.Join(s.Dir, runID, "events.jsonl")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(string(data), "\n")
	if err := os.WriteFile(path, []byte(strings.Join(lines[:i+1], "")), 0o600); err != nil {
		t.Fatal(err)
	}
}

// resumeStored does what `runs resume` does: lock, read, plan, append.
func resumeStored(t *testing.T, s store.Store, runID string, retry ...string) run.Result {
	t.Helper()
	result, err := attemptResume(t, s, runID, agentruntime.Options{}, nil, retry...)
	if err = errors.Join(err, result.PersistError); err != nil {
		t.Fatal(err)
	}
	return result
}

// preparedResume is a planned resume of a held run.
type preparedResume struct {
	warnings []resume.Warning
	// run executes it and closes the writer and the lock.
	run func() (run.Result, error)
	// stderr is what the process record had to say.
	stderr *bytes.Buffer
}

// prepareResume takes the run lock, gathers the facts and plans, with options of
// its own and with disturb run between the plan and the resume. A refusal leaves
// the lock free.
func prepareResume(t *testing.T, s store.Store, runID string, options agentruntime.Options, disturb func(), retry ...string) (preparedResume, error) {
	t.Helper()
	reopening, err := s.Reopen(runID)
	if err != nil {
		t.Fatal(err)
	}
	processes, err := resumeProcessFacts(context.Background(), newProcessReporter(s), reopening, commandProcessGroups)
	if err != nil {
		return preparedResume{}, errors.Join(err, reopening.Close())
	}
	manifest, err := s.ReadManifest(runID)
	if err != nil {
		t.Fatal(err)
	}
	definition, _, err := readDefinitionBytes(manifest.GraphPath)
	if err != nil {
		t.Fatal(err)
	}
	resumption, err := storedResumption(t, s, manifest, definition, reopening.Record.Events, processes, retry)
	if err != nil {
		return preparedResume{}, errors.Join(err, reopening.Close())
	}
	writer := reopening.DeferredWriter()
	stderr := &bytes.Buffer{}
	record := recordProcesses(writer, stderr)
	executor := selectExecutor(definition, nil, proctree.Policy{}, record)
	if disturb != nil {
		disturb()
	}
	options.GraphVersion, options.Clock, options.IDs, options.MaxConcurrency = yamlgraph.Marshal, system.Clock{}, system.IDs{}, 2
	options.Persist, options.AcceptedValues = writer.Append, writer
	return preparedResume{warnings: resumption.Plan.Warnings, stderr: stderr, run: func() (run.Result, error) {
		result, err := agentruntime.Resume(context.Background(), definition, resumption, executor, options)
		// A writer that failed returns its latched error again from Close.
		if cerr := writer.Close(); err == nil && result.PersistError == nil {
			err = cerr
		}
		return result, errors.Join(err, reopening.Close())
	}}, nil
}

// attemptResume is resumeStored with options of its own and with disturb run
// between the plan and the resume; it returns what Resume returned.
func attemptResume(t *testing.T, s store.Store, runID string, options agentruntime.Options, disturb func(), retry ...string) (run.Result, error) {
	t.Helper()
	prepared, err := prepareResume(t, s, runID, options, disturb, retry...)
	if err != nil {
		return run.Result{}, err
	}
	return prepared.run()
}

func storedResumption(t *testing.T, s store.Store, manifest store.Manifest, definition *graph.Definition, log []events.Event, processes resume.ProcessFacts, retry []string) (agentruntime.Resumption, error) {
	t.Helper()
	version, err := graph.SemanticVersion(definition, yamlgraph.Marshal)
	if err != nil {
		t.Fatal(err)
	}
	facts := resume.Facts{
		LockAcquired: true, Processes: processes, Manifest: true, Definition: definition, GraphVersion: version,
		GraphInputs: manifest.GraphInputs, ValueFiles: map[string]resume.ValueFileState{}, Workspace: true,
		Integration: resume.IntegrationRef{Observed: true},
	}
	values := map[string]graph.Value{}
	read := func(hash string) graph.Value {
		value, state, err := s.ReadValue(manifest.RunID, hash)
		if err != nil {
			t.Fatal(err)
		}
		facts.ValueFiles[hash], values[hash] = state, value
		return value
	}
	inputs := map[string]graph.Value{}
	for name, hash := range manifest.GraphInputs {
		inputs[name] = read(hash)
	}
	outputs := map[string]map[string]graph.Value{}
	for _, e := range log {
		if p, ok := e.Payload.(events.NodeFinishedPayload); ok {
			for port, hash := range p.ValueRef {
				if outputs[e.NodeID] == nil {
					outputs[e.NodeID] = map[string]graph.Value{}
				}
				outputs[e.NodeID][port] = read(hash)
			}
		}
	}
	plan, err := resume.Build(log, facts, resume.Selection{Retry: retry})
	if err != nil {
		return agentruntime.Resumption{}, err
	}
	for id := range outputs {
		if !slices.Contains(plan.Kept, id) {
			delete(outputs, id)
		}
	}
	return agentruntime.Resumption{Log: log, Plan: plan, Inputs: inputs, Outputs: outputs}, nil
}

// requireStoreMatches reads the run again and compares what the log says with
// what Resume returned.
func requireStoreMatches(t *testing.T, s store.Store, runID string, result run.Result, resumes int) {
	t.Helper()
	record, err := s.Read(runID)
	if err != nil {
		t.Fatal(err)
	}
	if record.Summary.Status != string(result.State) || record.Summary.ResumeCount != resumes {
		t.Errorf("store: %s after %d resumes; result: %s", record.Summary.Status, record.Summary.ResumeCount, result.State)
	}
	stored, returned := map[string]string{}, map[string]string{}
	for _, e := range record.Events {
		switch p := e.Payload.(type) {
		case events.NodeFinishedPayload:
			stored[e.NodeID] = p.Status + " " + string(e.NodeRunID)
		case events.NodeTerminatedPayload:
			stored[e.NodeID] = p.Status + " " + string(e.NodeRunID)
		}
	}
	for _, node := range result.Nodes {
		returned[node.NodeID] = string(node.State) + " " + string(node.NodeRunID)
	}
	if !reflect.DeepEqual(stored, returned) {
		t.Errorf("nodes in the log: %v\nin the result: %v", stored, returned)
	}
}

func counts(t *testing.T, work string) map[string]int {
	t.Helper()
	got := map[string]int{}
	for _, name := range []string{"a", "b", "c", "d"} {
		data, err := os.ReadFile(filepath.Join(work, name))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		got[name] = strings.Count(string(data), "ran")
	}
	return got
}

func lastOutput(result run.Result) string {
	if len(result.Outputs) != 1 {
		return ""
	}
	text, _ := result.Outputs[0].Value.AsString()
	return text
}

func TestResumedRuntimeRunReadsBackFromTheStore(t *testing.T) {
	s, work, runID := resumableStored(t, "", exitOK)
	cutLog(t, s, runID, events.NodeStarted, "b")

	first := resumeStored(t, s, runID, "b")
	if first.State != run.RunSucceeded || string(first.RunID) != runID || lastOutput(first) != "j>a>b>d" {
		t.Fatalf("%s %q %+v", first.State, lastOutput(first), first.Failure)
	}
	requireStoreMatches(t, s, runID, first, 1)
	if got := counts(t, work); !reflect.DeepEqual(got, map[string]int{"a": 1, "b": 2, "c": 1, "d": 2}) {
		t.Fatalf("executions = %v", got)
	}

	// Interrupted again, during the resume: b is accepted now and stays.
	cutLog(t, s, runID, events.NodeReady, "d")
	second := resumeStored(t, s, runID)
	if second.State != run.RunSucceeded || lastOutput(second) != "j>a>b>d" {
		t.Fatalf("%s %q %+v", second.State, lastOutput(second), second.Failure)
	}
	requireStoreMatches(t, s, runID, second, 2)
	if got := counts(t, work); !reflect.DeepEqual(got, map[string]int{"a": 1, "b": 2, "c": 1, "d": 3}) {
		t.Fatalf("executions = %v", got)
	}
}

func TestResumedRuntimeRunThatOnlyFinishesStartsNoProcess(t *testing.T) {
	s, work, runID := resumableStored(t, "; exit 3", exitRun)
	cutLog(t, s, runID, events.NodeFinished, "d")

	result := resumeStored(t, s, runID)
	if result.State != run.RunFailed || result.Failure == nil || result.Failure.NodeID != "d" {
		t.Fatalf("%s %+v", result.State, result.Failure)
	}
	requireStoreMatches(t, s, runID, result, 1)
	if got := counts(t, work); !reflect.DeepEqual(got, map[string]int{"a": 1, "b": 1, "c": 1, "d": 1}) {
		t.Fatalf("executions = %v", got)
	}
}

// tear appends an unfinished line to the log, as a crash during a write leaves,
// and returns the log as it was before and after.
func tear(t *testing.T, s store.Store, runID string) (whole, torn []byte) {
	t.Helper()
	path := filepath.Join(s.Dir, runID, "events.jsonl")
	whole, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	torn = append(slices.Clone(whole), `{"schema_ver`...)
	if err := os.WriteFile(path, torn, 0o600); err != nil {
		t.Fatal(err)
	}
	return whole, torn
}

// A resume the runtime refuses, and one that cannot proceed, change nothing:
// the torn line stays and the run lock is free. A successful one removes it.
func TestResumeChangesNothingBeforeRunResumed(t *testing.T) {
	s, work, runID := resumableStored(t, "", 0)
	cutLog(t, s, runID, events.NodeStarted, "b")
	_, torn := tear(t, s, runID)
	before := counts(t, work)
	path := filepath.Join(s.Dir, runID, "events.jsonl")

	options := agentruntime.Options{LogRedactions: []string{"\xff"}, RecordValues: true}
	if _, err := attemptResume(t, s, runID, options, nil, "b"); err == nil {
		t.Fatal("the preflight accepted invalid redactions")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, torn) {
		t.Fatalf("a refusal changed the log: %v", err)
	}

	changed := append(slices.Clone(torn), 'x')
	disturb := func() {
		if err := os.WriteFile(path, changed, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	result, err := attemptResume(t, s, runID, agentruntime.Options{}, disturb, "b")
	after, rerr := os.ReadFile(path)
	if err != nil || result.PersistError == nil || rerr != nil || !bytes.Equal(after, changed) || !reflect.DeepEqual(counts(t, work), before) {
		t.Fatalf("a failed proceed: %v, %v, %v, ran %v", err, result.PersistError, rerr, counts(t, work))
	}

	if err := os.WriteFile(path, torn, 0o600); err != nil {
		t.Fatal(err)
	}
	// resumeStored takes the run lock again, so this also shows it was released.
	requireStoreMatches(t, s, runID, resumeStored(t, s, runID, "b"), 1)
	after, err = os.ReadFile(path)
	if err != nil || bytes.Contains(after, []byte(`{"schema_ver{`)) || !bytes.HasSuffix(after, []byte("\n")) {
		t.Fatalf("the torn line is still there: %v", err)
	}
}
