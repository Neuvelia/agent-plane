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

// The F3.7 criterion 6 and F3.10a tests run the real runtime with a test
// adapter, persist the run through the store writer and export it with the runs
// export command. Usage travels as usage_recorded (ADR-0107); a declared Agent
// `usage` output, when values are recorded, adds only the model name.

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

// redAttemptUsage is reported by the rejected attempt. The numbers differ from
// those of the accepted one, so that a mixed up or summed cell is visible.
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

// attemptUsage returns the compacted usage object of every attempt of the only
// node, "" for an attempt without one.
func attemptUsage(t *testing.T, doc usageExport) []string {
	t.Helper()
	var usage []string
	for _, attempt := range doc.Nodes[0].Attempts {
		var compact bytes.Buffer
		if attempt.Usage != nil {
			if err := json.Compact(&compact, attempt.Usage); err != nil {
				t.Fatal(err)
			}
		}
		usage = append(usage, compact.String())
	}
	return usage
}

const (
	redUsageJSON   = `{"input_tokens":987654321,"output_tokens":876543219,"provider_cost":"7.65432198"}`
	greenUsageJSON = `{"input_tokens":0,"output_tokens":37,"provider_cost":"0.0125","currency":"USD"`
)

// The rejected and the accepted attempt both carry their own usage, once, and
// the recorded output of the accepted one is not counted again.
//
// roadmap: F3.10a-AC1, F3.10-AC2, F3.7-AC2
func TestRunsExportCarriesUsageOfTheRejectedAndTheAcceptedAttempt(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name         string
		recordValues bool
		accepted     string
	}{
		{"values recorded", true, greenUsageJSON + `,"model_name":"mock-model-1"}`},
		{"no value recording", false, greenUsageJSON + `}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			storeDir := t.TempDir()
			runID := storeMockRun(t, storeDir, usageGraph, loopUsageAdapter(), test.recordValues)

			doc := decodeUsageExport(t, exportRun(t, storeDir, runID, "json"))
			attempts := doc.Nodes[0].Attempts
			if doc.Status != "succeeded" || len(attempts) != 2 || attempts[0].Status != "rejected" || attempts[1].Status != "accepted" {
				t.Fatalf("export = %+v", doc)
			}
			if got, want := attemptUsage(t, doc), []string{redUsageJSON, test.accepted}; !reflect.DeepEqual(got, want) {
				t.Errorf("JSON usage = %q, want %q", got, want)
			}
			cells := usageCells(t, exportRun(t, storeDir, runID, "csv"))
			want := [][]string{{"1", "987654321", "876543219", "7.65432198"}, {"2", "0", "37", "0.0125"}}
			if !reflect.DeepEqual(cells, want) {
				t.Errorf("csv attempt/usage cells = %q, want %q", cells, want)
			}
		})
	}
}

// roadmap: F3.10a-AC1, F3.10-AC2
func TestRunsExportOfAFailedAgentNodeCarriesWhatTheAdapterReported(t *testing.T) {
	t.Parallel()
	storeDir := t.TempDir()
	adapter := &adaptertest.MockAdapter{AdapterID: usageAdapterID, Report: usageReport(),
		Output: agent.AgentExecutionOutput{Usage: greenAttemptUsage}, ExecuteErr: errors.New("provider refused the task")}
	runID := storeMockRun(t, storeDir, failingUsageGraph, adapter, false)

	doc := decodeUsageExport(t, exportRun(t, storeDir, runID, "json"))
	node := doc.Nodes[0]
	if doc.Status != string(run.RunFailed) || node.Status != "failed" || len(node.Attempts) != 1 {
		t.Fatalf("export = %+v", doc)
	}
	if got := attemptUsage(t, doc); got[0] != greenUsageJSON+`}` {
		t.Errorf("usage of the failed node = %q", got[0])
	}
	cells := usageCells(t, exportRun(t, storeDir, runID, "csv"))
	if want := [][]string{{"1", "0", "37", "0.0125"}}; !reflect.DeepEqual(cells, want) {
		t.Errorf("csv usage cells of the failed node = %q, want %q", cells, want)
	}
}

// roadmap: F3.10a-AC1
func TestRunsExportWithoutReportedUsageIsUnknownNeverZero(t *testing.T) {
	t.Parallel()
	storeDir := t.TempDir()
	adapter := loopUsageAdapter()
	adapter.Output.Usage, adapter.corrected.Usage = nil, &agent.UsageMetadata{OutputTokens: int64Ref(5)}
	runID := storeMockRun(t, storeDir, usageGraph, adapter, true)

	doc := decodeUsageExport(t, exportRun(t, storeDir, runID, "json"))
	if got, want := attemptUsage(t, doc), []string{"", `{"output_tokens":5}`}; !reflect.DeepEqual(got, want) {
		t.Errorf("JSON usage = %q, want %q", got, want)
	}
	cells := usageCells(t, exportRun(t, storeDir, runID, "csv"))
	if want := [][]string{{"1", "", "", ""}, {"2", "", "5", ""}}; !reflect.DeepEqual(cells, want) {
		t.Errorf("csv attempt/usage cells = %q, want %q", cells, want)
	}
}
