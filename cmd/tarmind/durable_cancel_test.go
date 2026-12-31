package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/proctree"
	rt "github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/shell"
	"github.com/Neuvelia/tarmind/internal/store"
)

// wireEvent is the part of a stored event the durable-fact reducer reads. It is
// decoded from JSON so a fresh `runs show --json` process and an in-process
// store.Read go through the same reducer, with no typed in-memory state.
type wireEvent struct {
	Type    string `json:"type"`
	NodeID  string `json:"node_id"`
	Payload struct {
		Status      string `json:"status"`
		FailureKind string `json:"failure_kind"`
		Reason      string `json:"reason"`
		Leaked      int    `json:"leaked"`
	} `json:"payload"`
}

type nodeFact struct{ Status, FailureKind, Reason string }

// durableFacts is run and node state rebuilt from stored events alone.
type durableFacts struct {
	RunStatus, RunReason string
	Nodes                map[string]nodeFact
	Leaked               int
	Abandoned            []string // node IDs with executor_abandoned
	Types                []string
}

func reduceDurable(wire []wireEvent) durableFacts {
	facts := durableFacts{Nodes: map[string]nodeFact{}}
	for _, e := range wire {
		facts.Types = append(facts.Types, e.Type)
		switch e.Type {
		case "node_finished", "node_terminated":
			facts.Nodes[e.NodeID] = nodeFact{e.Payload.Status, e.Payload.FailureKind, e.Payload.Reason}
		case "process_terminated":
			facts.Leaked += e.Payload.Leaked
		case "executor_abandoned":
			facts.Abandoned = append(facts.Abandoned, e.NodeID)
		case "run_finished":
			facts.RunStatus, facts.RunReason = e.Payload.Status, e.Payload.Reason
		}
	}
	return facts
}

// assertDurableOrder checks cancel_requested < process_terminated < node
// terminal < run_finished by first occurrence, and exactly one run_finished
// last. wantProcess says a process_terminated must be present.
func assertDurableOrder(t *testing.T, types []string, wantProcess bool) {
	t.Helper()
	first := func(typ ...string) int {
		best := -1
		for _, name := range typ {
			if i := slices.Index(types, name); i >= 0 && (best < 0 || i < best) {
				best = i
			}
		}
		return best
	}
	request, process, terminal, finished := first("cancel_requested"), first("process_terminated"), first("node_finished", "node_terminated"), slices.Index(types, "run_finished")
	if request < 0 || terminal < 0 || finished != len(types)-1 || (wantProcess && process < 0) {
		t.Fatalf("incomplete log: cancel_requested %d, process_terminated %d, node terminal %d, run_finished %d of %d: %v", request, process, terminal, finished, len(types), types)
	}
	if process >= 0 && (request >= process || process >= terminal) || request >= terminal || terminal >= finished {
		t.Fatalf("order: cancel_requested %d, process_terminated %d, node terminal %d, run_finished %d: %v", request, process, terminal, finished, types)
	}
}

func wireOfTyped(t *testing.T, typed []events.Event) []wireEvent {
	t.Helper()
	raw, err := json.Marshal(typed)
	if err != nil {
		t.Fatal(err)
	}
	var wire []wireEvent
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	return wire
}

// liveDoc is the --json run document of the live process.
type liveDoc struct {
	RunID  string `json:"run_id"`
	Status string `json:"status"`
	Reason string `json:"reason"`
	Nodes  []struct {
		NodeID      string `json:"node_id"`
		Status      string `json:"status"`
		FailureKind string `json:"failure_kind"`
		Reason      string `json:"reason"`
	} `json:"nodes"`
}

func (d liveDoc) facts() durableFacts {
	facts := durableFacts{RunStatus: d.Status, RunReason: d.Reason, Nodes: map[string]nodeFact{}}
	for _, n := range d.Nodes {
		facts.Nodes[n.NodeID] = nodeFact{n.Status, n.FailureKind, n.Reason}
	}
	return facts
}

// sameState compares what the live result and the store both state: run status
// and reason, and every node's status, failure kind and reason.
func sameState(t *testing.T, live, stored durableFacts) {
	t.Helper()
	if live.RunStatus != stored.RunStatus || live.RunReason != stored.RunReason || !reflect.DeepEqual(live.Nodes, stored.Nodes) {
		t.Fatalf("live state %+v does not match the state rebuilt from the store %+v", live, stored)
	}
}

// sameTypes checks that the store holds every event the live run delivered, in
// the same order (persist-before-deliver, ADR-0027).
func sameTypes(t *testing.T, live, stored durableFacts) {
	t.Helper()
	if !reflect.DeepEqual(live.Types, stored.Types) {
		t.Fatalf("live events %v, stored events %v", live.Types, stored.Types)
	}
}

// showFresh rebuilds facts in a new process: `runs show --json` reads only the
// store directory.
func showFresh(t *testing.T, binary, dir, runID string) durableFacts {
	t.Helper()
	out, err := exec.Command(binary, "runs", "show", runID, "--store-dir", dir, "--json").Output()
	if err != nil {
		t.Fatalf("runs show: %v", err)
	}
	var doc struct {
		Status string      `json:"status"`
		Events []wireEvent `json:"events"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatalf("runs show output: %v %q", err, out)
	}
	facts := reduceDurable(doc.Events)
	if doc.Status != facts.RunStatus {
		t.Fatalf("runs show status %q, run_finished status %q", doc.Status, facts.RunStatus)
	}
	return facts
}

type durableCase struct {
	name       string
	graph      string
	interrupt  bool
	wantExit   int
	wantStatus string
	wantReason string
	wantNode   nodeFact
}

func durableCases() []durableCase {
	waiting := strings.Replace(oneNode, `"echo"]`, `"wait"]`, 1)
	return []durableCase{
		{name: "interrupt", graph: oneNode, interrupt: true, wantExit: exitInterrupted, wantStatus: "cancelled", wantReason: "interrupt", wantNode: nodeFact{"cancelled", "", "interrupt"}},
		{name: "node timeout", graph: strings.Replace(waiting, "    type: shell\n", "    type: shell\n    timeout_seconds: 1\n", 1), wantExit: exitRun, wantStatus: "failed", wantReason: "node_timeout", wantNode: nodeFact{"failed", "timeout", "node_timeout"}},
		{name: "run timeout", graph: strings.Replace(waiting, "inputs: {}\n", "inputs: {}\nlimits: {run_timeout_seconds: 1}\n", 1), wantExit: exitRunTimeout, wantStatus: "cancelled", wantReason: "run_timeout", wantNode: nodeFact{"cancelled", "", "run_timeout"}},
	}
}

// startDurableRun runs the built CLI against a store and waits for it, sending
// an interrupt once the child is live when the case asks for one.
func startDurableRun(t *testing.T, binary, dir string, tc durableCase) liveDoc {
	t.Helper()
	body, ready := tc.graph, filepath.Join(t.TempDir(), "ready")
	if tc.interrupt {
		body = strings.Replace(body, `"echo"]`, `"write-wait", `+jsonString(ready)+`]`, 1)
	}
	args := []string{"run", graphFile(t, body), "--json", "--store-dir", dir}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var stdout, stderr bytes.Buffer
	command := exec.CommandContext(ctx, binary, args...)
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill() })
	if tc.interrupt {
		awaitFile(ctx, t, ready)
		if err := command.Process.Signal(os.Interrupt); err != nil {
			t.Fatal(err)
		}
	}
	if code := exitCodeOf(t, command.Wait()); code != tc.wantExit {
		t.Fatalf("exit %d, want %d; stderr=%q", code, tc.wantExit, stderr.String())
	}
	var doc liveDoc
	if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
		t.Fatalf("--json output: %v %q", err, stdout.Bytes())
	}
	return doc
}

// The cancel and termination facts of a run that really ended by interrupt,
// node timeout or run timeout are in the append-only store, and a fresh process
// rebuilds the same run and node state and reason from them (F3.4 D criterion:
// no in-memory data).
//
// roadmap: F3.4-AC2
func TestCancelAndTerminationFactsRebuildFromTheStoreAlone(t *testing.T) {
	t.Parallel()
	binary := builtCLI(t)
	for _, tc := range durableCases() {
		t.Run(tc.name, func(t *testing.T) {
			if tc.interrupt && runtime.GOOS == "windows" {
				t.Skip("interrupt test uses Unix process signals")
			}
			dir := t.TempDir()
			doc := startDurableRun(t, binary, dir, tc)
			live := doc.facts()
			if live.RunStatus != tc.wantStatus || live.RunReason != tc.wantReason || live.Nodes["work"] != tc.wantNode {
				t.Fatalf("live document = %+v", doc)
			}
			fromCLI := showFresh(t, binary, dir, doc.RunID)
			sameState(t, live, fromCLI)
			record, err := store.Store{Dir: dir}.Read(doc.RunID)
			if err != nil {
				t.Fatal(err)
			}
			fromStore := reduceDurable(wireOfTyped(t, record.Events))
			sameState(t, live, fromStore)
			if fromCLI.Leaked != 0 || fromStore.Leaked != 0 || !reflect.DeepEqual(fromCLI.Types, fromStore.Types) {
				t.Fatalf("leaked %d/%d, events %v vs %v", fromCLI.Leaked, fromStore.Leaked, fromCLI.Types, fromStore.Types)
			}
			assertDurableOrder(t, fromStore.Types, true)
		})
	}
}

// durableRun is one in-process run: the executor, the run context and the
// time limits.
type durableRun struct {
	executor rt.Executor
	ctx      context.Context
	limits   rt.TimeLimits
}

// persistedRun runs def in process with every event persisted through the real
// store writer, then reads the run back through a new store handle.
func persistedRun(t *testing.T, def *graph.Definition, in durableRun) (run.Result, durableFacts) {
	t.Helper()
	dir := t.TempDir()
	graphBytes, err := yamlgraph.Marshal(def)
	if err != nil {
		t.Fatal(err)
	}
	writer := store.Store{Dir: dir}.NewWriter(graphBytes)
	opts := rt.Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}, TimeLimits: in.limits, Persist: writer.Append}
	result, err := rt.Run(in.ctx, def, nil, in.executor, opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil || result.PersistError != nil {
		t.Fatalf("persist: close %v, run %v", err, result.PersistError)
	}
	record, err := store.Store{Dir: dir}.Read(string(result.RunID))
	if err != nil {
		t.Fatal(err)
	}
	return result, reduceDurable(wireOfTyped(t, record.Events))
}

// liveFacts reduces the live result in the same shape the store is reduced to.
func liveFacts(t *testing.T, result run.Result) durableFacts {
	t.Helper()
	facts := reduceDurable(wireOfTyped(t, result.Events))
	live := durableFacts{RunStatus: string(result.State), RunReason: string(result.Reason), Nodes: map[string]nodeFact{}}
	for _, n := range result.Nodes {
		fact := nodeFact{Status: string(n.State), Reason: string(n.Reason)}
		if n.Failure != nil {
			fact.FailureKind = string(n.Failure.Kind)
		}
		live.Nodes[n.NodeID] = fact
	}
	live.Leaked, live.Abandoned, live.Types = facts.Leaked, facts.Abandoned, facts.Types
	return live
}

// A leaked descendant count and an abandoned executor are durable too: the
// store gives back the same state, reason, leaked count and abandoned node as
// the live result. The leaked count is not part of the --json document, so the
// live side is the result's own event stream.
//
// roadmap: F3.4-AC2
func TestLeakedCountAndAbandonedExecutorRebuildFromTheStore(t *testing.T) {
	def := &graph.Definition{SchemaVersion: graph.SchemaVersionV0, ID: "durable", Inputs: map[string]graph.InputDefinition{}, Nodes: map[string]graph.NodeDefinition{"work": {Type: "shell"}}, Edges: []graph.EdgeDefinition{}, Outputs: map[string]graph.OutputDefinition{}}
	limits := rt.TimeLimits{SecondUnit: 20 * time.Millisecond, AbandonBound: 50 * time.Millisecond}
	t.Run("leaked descendants", func(t *testing.T) {
		started := make(chan struct{})
		executor := execFunc(func(ctx context.Context) error {
			close(started)
			<-ctx.Done()
			return &shell.ExecutionError{NodeID: "work", Kind: shell.FailureShutdown, Cause: &proctree.LeakError{Leaked: 3}, Termination: &proctree.Outcome{Method: proctree.MethodForced, Grace: time.Second, Elapsed: 2 * time.Second, Leaked: 3}}
		})
		ctx, cancel := context.WithCancelCause(context.Background())
		defer cancel(nil)
		go func() { <-started; cancel(run.CancelCause{Reason: run.CancelInterrupt}) }()
		result, stored := persistedRun(t, def, durableRun{executor, ctx, limits})
		live := liveFacts(t, result)
		if live.Leaked != 3 || stored.Leaked != 3 {
			t.Fatalf("leaked live %d, stored %d, want 3", live.Leaked, stored.Leaked)
		}
		sameState(t, live, stored)
		sameTypes(t, live, stored)
		assertDurableOrder(t, stored.Types, true)
	})
	t.Run("abandoned executor", func(t *testing.T) {
		started, release := make(chan struct{}), make(chan struct{})
		t.Cleanup(func() { close(release) })
		executor := execFunc(func(context.Context) error {
			close(started)
			<-release
			return nil
		})
		ctx, cancel := context.WithCancelCause(context.Background())
		defer cancel(nil)
		go func() { <-started; cancel(run.CancelCause{Reason: run.CancelInterrupt}) }()
		result, stored := persistedRun(t, def, durableRun{executor, ctx, limits})
		live := liveFacts(t, result)
		if !reflect.DeepEqual(stored.Abandoned, []string{"work"}) || stored.RunStatus != "cancelled" || stored.RunReason != "interrupt" || stored.Nodes["work"].Status != "cancelled" {
			t.Fatalf("stored facts = %+v", stored)
		}
		sameState(t, live, stored)
		if !reflect.DeepEqual(live.Abandoned, stored.Abandoned) || stored.Leaked != 0 {
			t.Fatalf("abandoned live %v, stored %v, leaked %d", live.Abandoned, stored.Abandoned, stored.Leaked)
		}
		sameTypes(t, live, stored)
		assertDurableOrder(t, stored.Types, false)
	})
}

// execFunc adapts a function to the node executor, ignoring inputs and outputs.
type execFunc func(ctx context.Context) error

func (f execFunc) ExecuteNode(ctx context.Context, _ string, _ graph.NodeDefinition, _ map[string]graph.Value) (map[string]graph.Value, error) {
	return nil, f(ctx)
}
