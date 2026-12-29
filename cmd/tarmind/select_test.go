package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// selectGraph writes a schema-v1 graph whose producer prints a JSON report and
// whose consumer receives two selected members: a number it never reads and a
// string it writes to marker. namePointer is the select of the string.
func selectGraph(t *testing.T, marker, namePointer string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "select.yaml")
	graph := `schema_version: 1
id: select-run
inputs: {}
nodes:
  report:
    type: shell
    config: {command: /usr/bin/printf, args: ['{"result":{"count":42,"name":"alpha"}}'], stdout_json: true}
    outputs:
      json: {type: json, required: true}
  consume:
    type: shell
    config: {command: /bin/sh, args: ["-c", 'printf "%s" "$NAME" > "$MARKER"; printf "%s" "$NAME"'], input_env: {name: NAME}, env: {MARKER: "` + marker + `"}}
    inputs:
      count: {type: number, required: true}
      name: {type: string, required: true}
    outputs:
      stdout: {type: string, required: true}
edges:
  - {from: report.outputs.json, to: consume.inputs.count, select: /result/count}
  - {from: report.outputs.json, to: consume.inputs.name, select: "` + namePointer + `"}
outputs:
  name: {from: consume.outputs.stdout}
`
	if err := os.WriteFile(path, []byte(graph), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

type selectRunOutput struct {
	Status  string            `json:"status"`
	Outputs []json.RawMessage `json:"outputs"`
	Events  []events.Event    `json:"events"`
	Failure *struct {
		NodeID      string `json:"node_id"`
		Kind        string `json:"kind"`
		Diagnostics []struct {
			Code     string `json:"code"`
			Message  string `json:"message"`
			Location struct {
				EdgeIndex *int `json:"edge_index"`
			} `json:"location"`
		} `json:"diagnostics"`
	} `json:"failure"`
}

func runSelectGraph(t *testing.T, args ...string) (int, selectRunOutput) {
	t.Helper()
	code, out, errout := cli(t, append([]string{"run"}, args...)...)
	var parsed selectRunOutput
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("code=%d stderr=%s: %v", code, errout, err)
	}
	return code, parsed
}

// roadmap: F2.3b-AC3, F2.3b-AC10, F2.3b-AC11
func TestRunDeliversSelectedMembersAndRecordsThem(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh", "/usr/bin/printf")
	marker := filepath.Join(t.TempDir(), "marker")
	code, run := runSelectGraph(t, selectGraph(t, marker, "/result/name"), "--json", "--record-values")
	if code != 0 || run.Status != "succeeded" {
		t.Fatalf("code=%d run=%+v", code, run)
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "alpha" {
		t.Fatalf("consumer received %q (%v), want the selected string", data, err)
	}
	selected := map[string]events.ValueRecordedPayload{}
	for _, e := range run.Events {
		if p, ok := e.Payload.(events.ValueRecordedPayload); ok && p.Select != "" {
			if e.NodeID != "consume" || e.AttemptID != "" || e.SchemaVersion != events.SchemaVersion {
				t.Fatalf("selected value event = %+v", e)
			}
			selected[p.Port] = p
		}
	}
	if p := selected["count"]; p.Value == nil || *p.Value != "42" || p.Type != "number" || p.Select != "/result/count" {
		t.Fatalf("count = %+v", p)
	}
	if p := selected["name"]; p.Value == nil || *p.Value != "alpha" || p.Type != "string" || p.Select != "/result/name" {
		t.Fatalf("name = %+v", p)
	}
}

// roadmap: F2.3b-AC5
func TestRunFailsTheConsumerBeforeItStartsWhenTheSelectedPathIsMissing(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh", "/usr/bin/printf")
	marker := filepath.Join(t.TempDir(), "marker")
	code, run := runSelectGraph(t, selectGraph(t, marker, "/result/missing"), "--json")
	if code == 0 || run.Status != "failed" || run.Failure == nil {
		t.Fatalf("code=%d run=%+v", code, run)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("the consumer must not start: marker stat = %v", err)
	}
	failure := run.Failure
	if failure.NodeID != "consume" || failure.Kind != "binding" || len(failure.Diagnostics) != 1 {
		t.Fatalf("failure = %+v", failure)
	}
	diagnostic := failure.Diagnostics[0]
	if diagnostic.Code != "E_BINDING_SELECT_NOT_FOUND" || diagnostic.Location.EdgeIndex == nil || *diagnostic.Location.EdgeIndex != 1 || !strings.Contains(diagnostic.Message, `"/result/missing"`) {
		t.Fatalf("diagnostic = %+v", diagnostic)
	}
	for _, e := range run.Events {
		if e.Type == events.NodeStarted && e.NodeID == "consume" {
			t.Fatal("node_started emitted for the consumer")
		}
	}
}
