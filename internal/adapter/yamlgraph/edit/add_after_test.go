package edit

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// The desktop's "Add a step after" batches (F2.1b requirement 6), applied by the
// real edit package. desktop/test/add-after.test.tsx pins that the renderer
// sends exactly these operations.
// roadmap: F2.1b-AC7
func TestAddAfterBatchesOfTheDesktop(t *testing.T) {
	data, err := os.ReadFile("../../../../desktop/test/fixtures/add-after-batches.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Graph      string `json:"graph"`
		Definition struct {
			Nodes map[string]struct {
				Type    string                           `json:"type"`
				Outputs map[string]struct{ Type string } `json:"outputs"`
			} `json:"nodes"`
		} `json:"definition"`
		Cases []struct {
			Name string          `json:"name"`
			Kind string          `json:"kind"`
			Ops  json.RawMessage `json:"ops"`
			// NewError is a graph error the batch adds about another step; the
			// desktop does not offer such a kind.
			NewError string `json:"new_error"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	before := parse(t, fixture.Graph)
	for id, n := range fixture.Definition.Nodes {
		got := before.Nodes[id]
		if got.Type != n.Type || len(got.Outputs) != len(n.Outputs) {
			t.Fatalf("definition of %s does not match the graph text", id)
		}
		for port, p := range n.Outputs {
			if string(got.Outputs[port].Type) != p.Type {
				t.Fatalf("type of %s.%s does not match the graph text", id, port)
			}
		}
	}
	for _, c := range fixture.Cases {
		t.Run(c.Name, func(t *testing.T) {
			ops, err := Decode(c.Ops)
			if err != nil {
				t.Fatal(err)
			}
			res, err := Apply([]byte(fixture.Graph), ops)
			if err != nil {
				t.Fatal(err)
			}
			after, err := yamlgraph.Parse(res.Text)
			if err != nil {
				t.Fatal(err)
			}
			id := c.Kind + "_1"
			// A person who approves is shown what arrived.
			shown := c.Kind == "human"
			if got := after.Nodes[id].Config["context_inputs"] != nil; got != shown {
				t.Fatalf("context_inputs present %v, want %v:\n%s", got, shown, res.Text)
			}
			if after.Nodes[id].Type != c.Kind || len(after.Edges) != len(before.Edges)+1 {
				t.Fatalf("step or edge missing:\n%s", res.Text)
			}
			// The new step is incomplete (no command, no task); the connection is not.
			var added []string
			known := errorCodes(before)
			for _, code := range errorCodes(after) {
				if !slices.Contains(known, code) {
					added = append(added, code)
				}
			}
			var want []string
			if c.NewError != "" {
				want = []string{c.NewError}
			}
			if !slices.Equal(added, want) {
				t.Errorf("new graph errors %v, want %v:\n%s", added, want, res.Text)
			}
		})
	}
}

// A batch with one refused operation changes nothing.
// roadmap: F2.1b-AC7
func TestAddAfterRefusalChangesNothing(t *testing.T) {
	ops := []Op{{Op: OpAddNode, ID: "shell_1", Type: "shell"}, {Op: OpAddEdge, From: "a.outputs.missing", To: "shell_1.inputs.missing"}}
	if res, err := Apply([]byte(twoNodes), ops); err == nil {
		t.Fatalf("the batch was accepted:\n%s", res.Text)
	}
}

func errorCodes(def *graph.Definition) []string {
	var out []string
	for _, d := range graph.Validate(def).Diagnostics {
		if d.Severity == graph.SeverityError {
			out = append(out, string(d.Code))
		}
	}
	return out
}
