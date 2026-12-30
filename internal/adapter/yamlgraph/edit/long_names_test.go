package edit

import (
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

func oneNodeGraph(id string) string {
	return "schema_version: 0\nid: g\ninputs: {}\nnodes:\n  " + id + ":\n    type: shell\n    config: {command: \"true\"}\n\nedges: []\noutputs: {}\n"
}

// roadmap: F0.2-AC7
func TestAddAndRenameRefuseANodeIDOverTheLimit(t *testing.T) {
	atLimit, over := strings.Repeat("a", graph.MaxNodeIDLength), strings.Repeat("b", graph.MaxNodeIDLength+1)
	mustApply(t, oneNodeGraph("work"), Op{Op: OpAddNode, ID: atLimit, Type: "shell"})
	mustApply(t, oneNodeGraph("work"), Op{Op: OpRenameNode, ID: "work", NewID: atLimit})

	for _, op := range []Op{{Op: OpAddNode, ID: over, Type: "shell"}, {Op: OpRenameNode, ID: "work", NewID: over}} {
		e := applyErr(t, oneNodeGraph("work"), op)
		want := `node id "` + strings.Repeat("b", 64) + `..." is longer than 128 characters`
		if e.Code != CodeNodeID || e.Message != want || e.Suggestion != "use a node id of at most 128 characters" {
			t.Errorf("%s: %s %q (%s)", op.Op, e.Code, e.Message, e.Suggestion)
		}
	}
}

// A file that already breaks the limit is mended on the canvas by renaming.
//
// roadmap: F0.2-AC7
func TestALongNodeIDCanBeRenamedAndItsDiagnosticHasALine(t *testing.T) {
	long := strings.Repeat("a", graph.MaxNodeIDLength+1)
	src := oneNodeGraph(long)
	def, err := yamlgraph.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	diags := graph.Validate(def).Diagnostics
	if len(diags) != 1 || diags[0].Code != graph.NodeIDTooLongCode {
		t.Fatalf("diagnostics = %+v", diags)
	}
	if lines := DiagnosticLines([]byte(src), diags); lines[0] != 5 {
		t.Fatalf("line = %d, want 5", lines[0])
	}
	if got := mustApply(t, src, Op{Op: OpRenameNode, ID: long, NewID: "work"}); got != oneNodeGraph("work") {
		t.Fatalf("renamed:\n%s", got)
	}
}

// roadmap: F2.1-AC3
func TestEditingAllocatesInProportionToTheFile(t *testing.T) {
	const size, keys = 100_000, 2000
	var b strings.Builder
	b.WriteString("schema_version: 0\nid: g\ninputs: {}\nnodes: {}\nedges: []\noutputs: {}\nmetadata:\n  ? " + strings.Repeat("k", size) + "\n  :\n")
	for i := range keys {
		b.WriteString("\n    k" + strconv.Itoa(i) + ": v\n") // a blank line above, so paths are matched
	}
	src := []byte(b.String())

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := Apply(src, nil)
	runtime.ReadMemStats(&after)

	if err != nil {
		t.Fatal(err)
	}
	// A path kept whole per key would take size*keys = 200 MB, several times.
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 60_000_000 {
		t.Errorf("Apply allocated %d bytes for a %d byte file", allocated, len(src))
	}
}

// Elements are matched by path across a rename, also where a key contains the
// separators a path is written with.
//
// roadmap: F2.1-AC3
func TestBlankLinesFollowARenamedPath(t *testing.T) {
	orig := []byte("a:\n\n  x: 1\n\n  list:\n    - 1\n\n    - 2\n\"a.lit\": 3\n")
	out := []byte("b:\n  x: 1\n  list:\n    - 1\n    - 2\n\"b.lit\": 3\n")
	got := string(restoreBlankLines(orig, out, [][2]string{{"a", "b"}}))
	want := "b:\n\n  x: 1\n\n  list:\n    - 1\n\n    - 2\n\"b.lit\": 3\n"
	if got != want {
		t.Fatalf("got:\n%q\nwant:\n%q", got, want)
	}
	// The blank line of the key "a.x" belongs to the path b.x renamed from a.x.
	got = string(restoreBlankLines([]byte("k: 1\n\n\"a.x\": 2\n"), []byte("k: 1\n\"b.x\": 2\n"), [][2]string{{"a", "b"}}))
	if want := "k: 1\n\n\"b.x\": 2\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// A sequence under a renamed key keeps its blank lines, and of two elements
// written with one path the later one counts.
//
// roadmap: F2.1-AC3
func TestBlankLinesAtSequenceBoundariesAndRepeatedPaths(t *testing.T) {
	got := string(restoreBlankLines([]byte("a:\n  - 1\n\n  - 2\n"), []byte("b:\n  - 1\n  - 2\n"), [][2]string{{"a", "b"}}))
	if want := "b:\n  - 1\n\n  - 2\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	same := "x: 0\n\"a.b\": 1\na:\n  b: 2\n"
	got = string(restoreBlankLines([]byte("x: 0\n\"a.b\": 1\na:\n\n  b: 2\n"), []byte(same), nil))
	if want := "x: 0\n\"a.b\": 1\na:\n\n  b: 2\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// A refused operation says a long name shortened.
//
// roadmap: F0.2-AC6
func TestRefusedOperationsShortenLongNames(t *testing.T) {
	long := strings.Repeat("n", 5*graph.MaxNodeIDLength)
	cut := `"` + strings.Repeat("n", 64) + `..."`
	src := oneNodeGraph("work")
	for _, op := range []Op{
		{Op: OpRemoveGraphInput, ID: long},
		{Op: OpRemoveNode, ID: long},
		{Op: OpRemoveEdge, From: long + ".outputs.a", To: "work.inputs.b"},
	} {
		e := applyErr(t, src, op)
		if strings.Contains(e.Message+e.Suggestion, strings.Repeat("n", graph.MaxNodeIDLength+1)) || !strings.Contains(e.Message, strings.Repeat("n", 64)+"...") {
			t.Errorf("%s: %.300q", op.Op, e.Message)
		}
	}
	result, err := Apply([]byte(src), []Op{{Op: OpListConnections, To: long + ".inputs.a"}})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := result.Results[0].Query.Message, "node "+cut+" does not exist"; got != want {
		t.Errorf("query message = %.300q, want %q", got, want)
	}
}

// A node with an ID over the limit is offered in no connection list.
//
// roadmap: F0.2-AC6
func TestConnectionListsLeaveOutANodeIDOverTheLimit(t *testing.T) {
	long := strings.Repeat("n", graph.MaxNodeIDLength+1)
	node := func(id string) string {
		return "  " + id + ":\n    type: shell\n    config: {command: \"true\"}\n    inputs: {in: {type: string}}\n    outputs: {out: {type: string}}\n"
	}
	src := "schema_version: 0\nid: g\ninputs: {}\nnodes:\n" + node("a") + node("b") + node(long) + "edges: []\noutputs: {}\n"
	for name, c := range map[string]struct {
		op   Op
		want string
	}{
		"targets": {Op{Op: OpListConnections, From: "a.outputs.out"}, "a.inputs.in b.inputs.in"},
		"sources": {Op{Op: OpListConnections, To: "a.inputs.in"}, "a.outputs.out b.outputs.out"},
	} {
		result, err := Apply([]byte(src), []Op{c.op})
		if err != nil {
			t.Fatal(err)
		}
		var refs []string
		for _, o := range result.Results[0].Query.Options {
			refs = append(refs, o.Ref)
		}
		if got := strings.Join(refs, " "); got != c.want {
			t.Errorf("%s = %.300s, want %s", name, got, c.want)
		}
	}
}
