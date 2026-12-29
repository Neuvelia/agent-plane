package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/adaptertest"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/store"
)

// The F3.7 criterion 6 tests run the real runtime with a test adapter, persist
// the run through the store writer and export it with the runs export command,
// so usage travels the only path it has today: the declared Agent `usage`
// output, recorded as a value_recorded event (ADR-0023, ADR-0075).

const usageAdapterID = "mock"

// usageGraph is one Agent node that declares a usage output. Its embedded
// Gate accepts an attempt whose raw metadata says ok, so the first attempt is
// red and the second green.
const usageGraph = `schema_version: 0
id: usage-export
inputs: {}
nodes:
  work:
    type: agent
    config: {adapter: mock, task: implement, workspace: WORKSPACE, allowed_paths: [src/]}
    outputs:
      raw_metadata: {type: json, required: true}
      usage: {type: json}
    loop:
      max_attempts: 2
      gate:
        inputs:
          candidate: {type: json, required: true}
        config: {check_id: quality, kind: json_predicate, input: candidate, field: [ok], operator: eq, expected: true}
      bindings:
        - {from: candidate.outputs.raw_metadata, to: gate.inputs.candidate}
edges: []
outputs: {}
`

// failingUsageGraph is one Agent node without a loop whose adapter fails.
const failingUsageGraph = `schema_version: 0
id: usage-export-failed
inputs: {}
nodes:
  broken:
    type: agent
    config: {adapter: mock, task: implement, workspace: WORKSPACE}
    outputs:
      usage: {type: json}
edges: []
outputs: {}
`

// correctingMock is adaptertest.MockAdapter whose correction attempts (the
// ones that carry feedback) return corrected instead of the first output.
type correctingMock struct {
	*adaptertest.MockAdapter
	corrected agent.AgentExecutionOutput
}

func (m correctingMock) Execute(ctx context.Context, in agent.AgentExecutionInput) (agent.AgentExecutionOutput, error) {
	out, err := m.MockAdapter.Execute(ctx, in)
	if err != nil || in.Feedback == nil {
		return out, err
	}
	return m.corrected, nil
}

// usageReport is a capability report of an adapter that reports usage and
// takes correction feedback in a workspace, as a loop Agent requires.
func usageReport() agent.CapabilityReport {
	yes := true
	return agent.CapabilityReport{Available: true, CorrectionFeedback: &yes, UsageReporting: &yes, Workspace: &yes}
}

func int64Ref(v int64) *int64    { return &v }
func stringRef(v string) *string { return &v }

// redAttemptUsage is reported by the rejected attempt; it must never reach
// the export because only the accepted attempt's outputs are recorded. The
// numbers are long so that a random run id or graph hash cannot contain them.
var redAttemptUsage = &agent.UsageMetadata{InputTokens: int64Ref(987654321), OutputTokens: int64Ref(876543219), ProviderCost: stringRef("7.65432198")}

var greenAttemptUsage = &agent.UsageMetadata{
	InputTokens: int64Ref(0), OutputTokens: int64Ref(37), ProviderCost: stringRef("0.0125"),
	Currency: stringRef("USD"), ModelName: stringRef("mock-model-1"),
}

func loopUsageAdapter() correctingMock {
	return correctingMock{
		MockAdapter: &adaptertest.MockAdapter{AdapterID: usageAdapterID, Report: usageReport(),
			Output: agent.AgentExecutionOutput{RawMetadata: json.RawMessage(`{"ok":false}`), Usage: redAttemptUsage}},
		corrected: agent.AgentExecutionOutput{RawMetadata: json.RawMessage(`{"ok":true}`), Usage: greenAttemptUsage},
	}
}

// storeMockRun runs graphText with adapter through the runtime and persists it
// in storeDir exactly as `tarmind run --store-dir` does; it returns the run id.
func storeMockRun(t *testing.T, storeDir, graphText string, adapter agent.AgentAdapter, recordValues bool) string {
	t.Helper()
	graphBytes := []byte(strings.ReplaceAll(graphText, "WORKSPACE", quote(t.TempDir())))
	def, err := yamlgraph.Parse(graphBytes)
	if err != nil {
		t.Fatal(err)
	}
	writer := store.Store{Dir: storeDir}.NewWriter(graphBytes)
	executor := nodeExecutor{agents: agent.Executor{Adapters: map[agent.AdapterID]agent.AgentAdapter{usageAdapterID: adapter}}}
	opts := runtime.Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}, RecordValues: recordValues, Persist: writer.Append}
	result, err := runtime.Run(context.Background(), def, nil, executor, opts)
	if closeErr := writer.Close(); err == nil {
		err = errors.Join(closeErr, result.PersistError)
	}
	if err != nil || result.RunID == "" {
		t.Fatalf("run: %v (result %+v)", err, result)
	}
	return string(result.RunID)
}

// exportRun exports a stored run through the runs export command.
func exportRun(t *testing.T, storeDir, runID, format string) []byte {
	t.Helper()
	exit, out, errout := cli(t, "runs", "export", runID, "--format", format, "--store-dir", storeDir)
	if exit != 0 {
		t.Fatalf("runs export --format %s: exit=%d stderr=%s", format, exit, errout)
	}
	return []byte(out)
}

// usageExport is the part of export format v1 these tests read, declared
// locally so the test reads the document as an independent consumer would.
type usageExport struct {
	Status string `json:"status"`
	Nodes  []struct {
		NodeID   string `json:"node_id"`
		Status   string `json:"status"`
		Attempts []struct {
			Attempt int             `json:"attempt"`
			Status  string          `json:"status"`
			Usage   json.RawMessage `json:"usage"`
		} `json:"attempts"`
	} `json:"nodes"`
}

func decodeUsageExport(t *testing.T, raw []byte) usageExport {
	t.Helper()
	var doc usageExport
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode export: %v\n%s", err, raw)
	}
	if len(doc.Nodes) != 1 {
		t.Fatalf("want one node, got %+v", doc.Nodes)
	}
	return doc
}

// usageCells returns the attempt and the three usage_* cells of every CSV row.
func usageCells(t *testing.T, raw []byte) [][]string {
	t.Helper()
	rows, err := csv.NewReader(bytes.NewReader(raw)).ReadAll()
	if err != nil {
		t.Fatalf("read csv: %v", err)
	}
	header := strings.Join(rows[0], ",")
	if !strings.HasSuffix(header, ",attempt,status,verdict,reason_code,duration_ms,human_decision,usage_input_tokens,usage_output_tokens,usage_cost") || len(rows[0]) != 12 {
		t.Fatalf("header = %q", header)
	}
	cells := make([][]string, 0, len(rows)-1)
	for _, row := range rows[1:] {
		cells = append(cells, []string{row[3], row[9], row[10], row[11]})
	}
	return cells
}

// roadmap: F3.10-AC2, F3.7-AC2
func TestRunsExportCarriesRecordedUsageOfTheAcceptedAttemptOnly(t *testing.T) {
	storeDir := t.TempDir()
	runID := storeMockRun(t, storeDir, usageGraph, loopUsageAdapter(), true)

	doc := decodeUsageExport(t, exportRun(t, storeDir, runID, "json"))
	attempts := doc.Nodes[0].Attempts
	if doc.Status != "succeeded" || len(attempts) != 2 || attempts[0].Status != "rejected" || attempts[1].Status != "accepted" {
		t.Fatalf("export = %+v", doc)
	}
	if attempts[0].Usage != nil {
		t.Errorf("the red attempt carries usage %s", attempts[0].Usage)
	}
	want := `{"input_tokens":0,"output_tokens":37,"provider_cost":"0.0125","currency":"USD","model_name":"mock-model-1"}`
	var got bytes.Buffer
	if err := json.Compact(&got, attempts[1].Usage); err != nil || got.String() != want {
		t.Errorf("accepted attempt usage = %s (%v), want %s", attempts[1].Usage, err, want)
	}

	cells := usageCells(t, exportRun(t, storeDir, runID, "csv"))
	wantCells := [][]string{{"1", "", "", ""}, {"2", "0", "37", "0.0125"}}
	if !reflect.DeepEqual(cells, wantCells) {
		t.Errorf("csv attempt/usage cells = %q, want %q", cells, wantCells)
	}
}

// roadmap: F3.10-AC2
func TestRunsExportRejectedAttemptUsageNeverReachesTheExport(t *testing.T) {
	storeDir := t.TempDir()
	runID := storeMockRun(t, storeDir, usageGraph, loopUsageAdapter(), true)
	for _, format := range []string{"json", "csv"} {
		doc := string(exportRun(t, storeDir, runID, format))
		for _, reported := range []string{"987654321", "876543219", "7.65432198"} {
			if strings.Contains(doc, reported) {
				t.Errorf("%s export holds the rejected attempt's usage %q:\n%s", format, reported, doc)
			}
		}
	}
}

// roadmap: F3.10-AC2
func TestRunsExportOfAFailedAgentNodeHasUnknownUsage(t *testing.T) {
	storeDir := t.TempDir()
	adapter := &adaptertest.MockAdapter{AdapterID: usageAdapterID, Report: usageReport(),
		Output: agent.AgentExecutionOutput{Usage: greenAttemptUsage}, ExecuteErr: errors.New("provider refused the task")}
	runID := storeMockRun(t, storeDir, failingUsageGraph, adapter, true)

	doc := decodeUsageExport(t, exportRun(t, storeDir, runID, "json"))
	node := doc.Nodes[0]
	if doc.Status != string(run.RunFailed) || node.Status != "failed" || len(node.Attempts) != 1 {
		t.Fatalf("export = %+v", doc)
	}
	if node.Attempts[0].Usage != nil {
		t.Errorf("the failed node carries usage %s", node.Attempts[0].Usage)
	}
	cells := usageCells(t, exportRun(t, storeDir, runID, "csv"))
	if len(cells) != 1 || strings.Join(cells[0][1:], "") != "" {
		t.Errorf("csv usage cells of the failed node = %q, want empty", cells)
	}
}

// roadmap: F3.10-AC2
func TestRunsExportWithoutValueRecordingHasUnknownUsage(t *testing.T) {
	storeDir := t.TempDir()
	runID := storeMockRun(t, storeDir, usageGraph, loopUsageAdapter(), false)

	doc := decodeUsageExport(t, exportRun(t, storeDir, runID, "json"))
	if doc.Status != "succeeded" || len(doc.Nodes[0].Attempts) != 2 {
		t.Fatalf("export = %+v", doc)
	}
	for _, attempt := range doc.Nodes[0].Attempts {
		if attempt.Usage != nil {
			t.Errorf("attempt %d carries usage %s without value recording", attempt.Attempt, attempt.Usage)
		}
	}
	for _, row := range usageCells(t, exportRun(t, storeDir, runID, "csv")) {
		if strings.Join(row[1:], "") != "" {
			t.Errorf("csv usage cells = %q, want empty", row)
		}
	}
}
