//go:build linux || darwin

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
)

// F3.3 T8: what resumed runs report while they live equals what the stored log
// alone gives, also after two crashes.

// lineageDoc is a -> b -> c -> d, where b and c are held.
func lineageDoc(work string, b, c hold) string {
	step := func(id, before string) string {
		return shellNode(work, id, before+`printf '%s>`+id+`' "$IN"`, "in")
	}
	return "schema_version: 0\nid: resume-lineage\ninputs: {}\nnodes:\n" + shellNode(work, "a", "printf a") +
		step("b", b.script()+"; ") + step("c", c.script()+"; ") + step("d", "") +
		"edges:\n  - {from: a.outputs.stdout, to: b.inputs.in}\n  - {from: b.outputs.stdout, to: c.inputs.in}\n" +
		"  - {from: c.outputs.stdout, to: d.inputs.in}\noutputs: {last: {from: d.outputs.stdout}}\n"
}

// watched starts the command with --watch and returns, once said is a line it
// printed, every line so far. Those are states a live process reported.
func watched(t *testing.T, said string, args ...string) (*crashChild, []string) {
	t.Helper()
	child := startCrashChild(t, "TestCrashHelperProcess", "cli", true, append(args, "--watch")...)
	var lines []string
	for {
		line := child.next(t)
		lines = append(lines, line)
		if line == said {
			return child, lines
		}
	}
}

// killWatched kills a watched runner once its held node runs.
func killWatched(t *testing.T, s store.Store, child *crashChild, h hold) {
	t.Helper()
	pid := h.await(t, nil)
	id := onlyRunID(t, s.Dir)
	awaitRecorded(t, s, id, pid)
	child.kill()
	stopLeftovers(t, s, id)
}

// storedState is what the log alone says about a run and its nodes.
type storedState struct {
	status string
	nodes  map[string]cliNode
	// values is the value_ref of each node that has one.
	values map[string]map[string]string
}

// replay rebuilds the state from the stored events and requires them to be a
// well-formed log: sequence numbers without gaps, one run_finished, last, and at
// most one terminal event per node run, exactly one for the node run a node ends
// with. A node run abandoned by a crash has none.
func replay(t *testing.T, stored []map[string]any) storedState {
	t.Helper()
	data, err := json.Marshal(stored)
	if err != nil {
		t.Fatal(err)
	}
	var all []struct {
		Sequence  int    `json:"sequence"`
		Type      string `json:"type"`
		NodeID    string `json:"node_id"`
		NodeRunID string `json:"node_run_id"`
		Payload   struct {
			events.NodeFinishedPayload
		} `json:"payload"`
	}
	if err := json.Unmarshal(data, &all); err != nil {
		t.Fatal(err)
	}
	state := storedState{nodes: map[string]cliNode{}, values: map[string]map[string]string{}}
	terminals, runEnds := map[string]int{}, 0
	for i, e := range all {
		if e.Sequence != i+1 {
			t.Fatalf("event %d has sequence %d", i+1, e.Sequence)
		}
		switch events.Type(e.Type) {
		case events.NodeFinished, events.NodeTerminated:
			terminals[e.NodeRunID]++
			state.nodes[e.NodeID] = nodeOf(e.NodeID, e.NodeRunID, e.Payload.NodeFinishedPayload)
			state.values[e.NodeID] = e.Payload.ValueRef
		case events.RunFinished:
			runEnds++
			state.status = e.Payload.Status
		}
	}
	if runEnds != 1 || all[len(all)-1].Type != string(events.RunFinished) {
		t.Fatalf("%d run_finished events", runEnds)
	}
	for id, node := range state.nodes {
		if terminals[string(node.NodeRunID)] != 1 {
			t.Fatalf("node run of %s has %d terminal events", id, terminals[string(node.NodeRunID)])
		}
	}
	if len(terminals) != len(state.nodes) {
		t.Fatalf("an abandoned node run has a terminal event: %v, %v", terminals, state.nodes)
	}
	return state
}

func nodeOf(id, nodeRun string, p events.NodeFinishedPayload) cliNode {
	var node cliNode
	data := fmt.Sprintf(`{"node_id":%q,"node_run_id":%q,"status":%q,"failure_kind":%q,"reason":%q}`, id, nodeRun, p.Status, p.FailureKind, p.Reason)
	if err := json.Unmarshal([]byte(data), &node); err != nil {
		panic(err) // the fields are quoted strings
	}
	return node
}

// shownRun reads the run with `runs show` after the summary snapshot is removed,
// so that everything comes from the log.
func shownRun(t *testing.T, s store.Store, id string) liveDocument {
	t.Helper()
	if err := os.Remove(filepath.Join(s.Dir, id, "summary.json")); err != nil {
		t.Fatal(err)
	}
	done := runChild(t, "runs", "show", id, "--store-dir", s.Dir, "--json")
	if done.code != exitOK {
		t.Fatalf("code=%d %v", done.code, done.out)
	}
	return documentOf(t, done)
}

// requireReplayEqualsLive compares what the last process reported, and what the
// killed ones had said, with what the stored log alone gives.
func requireReplayEqualsLive(t *testing.T, s store.Store, live liveDocument, said []string, resumes int) {
	t.Helper()
	shown := shownRun(t, s, live.RunID)
	if !reflect.DeepEqual(shown.Events, storedLines(t, s.Dir, live.RunID)) {
		t.Fatal("runs show does not report the stored events")
	}
	state := replay(t, shown.Events)
	if shown.Status != live.Status || state.status != live.Status || shown.ResumeCount != resumes || listedRun(t, s.Dir).ResumeCount != resumes {
		t.Fatalf("live %s; replayed %s; shown %s after %d resumes", live.Status, state.status, shown.Status, shown.ResumeCount)
	}
	requireSameNodes(t, state, live.Nodes)
	requireSameSegment(t, shown.Events, live.Events)
	requireSameOutput(t, s, live, state.values["d"]["stdout"])
	requireSaid(t, state, said)
}

// requireSaid requires every end of a node that a killed process printed to be
// what the log says.
func requireSaid(t *testing.T, state storedState, said []string) {
	t.Helper()
	ends := 0
	for _, line := range said {
		words := strings.Fields(line)
		if len(words) < 2 || (words[1] != "succeeded" && words[1] != "failed") {
			continue
		}
		ends++
		if got := state.nodes[words[0]].Status; string(got) != words[1] {
			t.Fatalf("a killed process said %q, the log says %s", line, got)
		}
	}
	if ends == 0 {
		t.Fatal("the killed processes reported no node end")
	}
}

// ended reports whether a line says that node succeeded.
func ended(said []string, node string) bool {
	return slices.ContainsFunc(said, func(line string) bool { return strings.HasPrefix(line, node+" succeeded") })
}

func requireSameNodes(t *testing.T, state storedState, live []cliNode) {
	t.Helper()
	if len(live) != len(state.nodes) {
		t.Fatalf("nodes reported %+v, replayed %+v", live, state.nodes)
	}
	for _, node := range live {
		node.AcceptedAttemptID = "" // not part of a terminal event
		if state.nodes[node.NodeID] != node {
			t.Fatalf("node reported %+v, replayed %+v", node, state.nodes[node.NodeID])
		}
	}
}

// requireSameSegment requires the events the last process showed to be the
// stored log from its run_resumed on.
func requireSameSegment(t *testing.T, stored, live []map[string]any) {
	t.Helper()
	from := len(stored) - len(live)
	if from < 0 || len(live) == 0 || live[0]["type"] != string(events.RunResumed) || !reflect.DeepEqual(stored[from:], live) {
		t.Fatalf("the %d events shown are not the end of the %d stored", len(live), len(stored))
	}
}

func requireSameOutput(t *testing.T, s store.Store, live liveDocument, hash string) {
	t.Helper()
	if len(live.Outputs) != 1 || live.Outputs[0].Value != "a>b>c>d" {
		t.Fatalf("outputs %+v", live.Outputs)
	}
	requireStoredText(t, s, live.RunID, hash, "a>b>c>d")
}

func TestResumedRunReplaysToLiveState(t *testing.T) {
	t.Parallel()
	work, b, c := t.TempDir(), newHold(t), newHold(t)
	s := store.Store{Dir: t.TempDir()}
	graph := graphFile(t, lineageDoc(work, b, c))
	first, said := watched(t, "b running", "run", graph, "--store-dir", s.Dir, "--resumable")
	killWatched(t, s, first, b)
	open(t, b, c)

	code, live := resumeChild(t, s, onlyRunID(t, s.Dir), "--retry", "b")
	if code != exitOK || !ended(said, "a") {
		t.Fatalf("code=%d %+v %q", code, live, said)
	}
	requireReplayEqualsLive(t, s, live, said, 1)
	executed(t, work, map[string]int{"a": 1, "b": 2, "c": 1, "d": 1})
}

func TestSecondInterruptionAndResume(t *testing.T) {
	t.Parallel()
	work, b, c := t.TempDir(), newHold(t), newHold(t)
	s := store.Store{Dir: t.TempDir()}
	graph := graphFile(t, lineageDoc(work, b, c))
	first, said := watched(t, "b running", "run", graph, "--store-dir", s.Dir, "--resumable")
	killWatched(t, s, first, b)
	id := onlyRunID(t, s.Dir)
	open(t, b)
	second, saidAgain := watched(t, "c running", "runs", "resume", id, "--store-dir", s.Dir, "--retry", "b")
	killWatched(t, s, second, c)
	open(t, c)

	code, live := resumeChild(t, s, id, "--retry", "c")
	said = append(said, saidAgain...)
	if code != exitOK || !ended(said, "a") || !ended(said, "b") {
		t.Fatalf("code=%d %+v %q", code, live, said)
	}
	requireReplayEqualsLive(t, s, live, said, 2)
	executed(t, work, map[string]int{"a": 1, "b": 2, "c": 2, "d": 1})
}
