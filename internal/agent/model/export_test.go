package model

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/runexport"
	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/store"
)

const exportGraph = `schema_version: 0
id: model-export
inputs: {}
nodes:
  work:
    type: agent
    config: {adapter: model, task: implement, workspace: %q, allowed_paths: [a.txt, b.txt]}
    outputs:
      usage: {type: json}
edges: []
outputs: {}
`

const meteredReply = `{"model":"m1","choices":[{"finish_reason":"stop","message":{"content":"=== FILE b.txt ===\naccepted\n=== END ===\n"}}],"usage":{"prompt_tokens":0,"completion_tokens":3,"cost":0.0125,"currency":"USD"}}`

// The usage comes from usage_recorded with or without value recording; the
// model name only from a recorded usage output.
//
// roadmap: F3.10-AC2, F3.10a-AC1
func TestModelUsageSurvivesStoredRunExport(t *testing.T) {
	for _, test := range []struct {
		name         string
		recordValues bool
		usage        *agent.UsageMetadata
		columns      []string
	}{
		{"recorded", true, &agent.UsageMetadata{InputTokens: new(int64(0)), OutputTokens: new(int64(3)), ProviderCost: new("0.0125"), Currency: new("USD"), ModelName: new("m1")}, []string{"0", "3", "0.0125"}},
		{"unrecorded", false, &agent.UsageMetadata{InputTokens: new(int64(0)), OutputTokens: new(int64(3)), ProviderCost: new("0.0125"), Currency: new("USD")}, []string{"0", "3", "0.0125"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			exported := exportModelRun(t, runtime.Options{RecordValues: test.recordValues})
			if got := jsonUsage(t, exported); !reflect.DeepEqual(got, test.usage) {
				t.Fatalf("JSON usage = %+v, want %+v", got, test.usage)
			}
			var output bytes.Buffer
			if err := runexport.WriteCSV(&output, exported); err != nil {
				t.Fatal(err)
			}
			rows, err := csv.NewReader(&output).ReadAll()
			if err != nil || len(rows) != 2 || len(rows[1]) != 12 || !slices.Equal(rows[1][9:], test.columns) {
				t.Fatalf("CSV rows = %v, error = %v", rows, err)
			}
		})
	}
}

func exportModelRun(t *testing.T, options runtime.Options) runexport.Run {
	t.Helper()
	fixture := newRig(t, "127.0.0.1", answer(200, meteredReply))
	workspace := fixture.call.Input.Workspace
	source := []byte(fmt.Sprintf(exportGraph, workspace))
	definition, err := yamlgraph.Parse(source)
	if err != nil {
		t.Fatal(err)
	}
	history := store.Store{Dir: t.TempDir()}
	writer := history.NewWriter(source)
	options.GraphVersion, options.Clock, options.IDs, options.Persist = yamlgraph.Marshal, system.Clock{}, system.IDs{}, writer.Append
	executor := agent.Executor{Adapters: map[agent.AdapterID]agent.AgentAdapter{"model": fixture.adapter()}}
	result, err := runtime.Run(t.Context(), definition, nil, executor, options)
	if err = errors.Join(err, result.PersistError, writer.Close()); err != nil {
		t.Fatal(err)
	}
	record, err := history.Read(string(result.RunID))
	if err != nil {
		t.Fatal(err)
	}
	exported, err := runexport.Build(runexport.Input{Events: record.Events, NodeTypes: map[string]string{"work": "agent"}})
	if err != nil || exported.Status != "succeeded" || len(fixture.provider.seen()) != 1 {
		t.Fatalf("model run status = %s, error = %v, failure = %+v", exported.Status, err, result.Failure)
	}
	if read(t, workspace, "b.txt") != "accepted\n" {
		t.Fatal("model response was not applied")
	}
	return exported
}

func jsonUsage(t *testing.T, exported runexport.Run) *agent.UsageMetadata {
	t.Helper()
	var output bytes.Buffer
	if err := runexport.WriteJSON(&output, exported); err != nil {
		t.Fatal(err)
	}
	var document struct {
		Nodes []struct {
			Attempts []struct {
				Usage *agent.UsageMetadata `json:"usage"`
			} `json:"attempts"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(output.Bytes(), &document); err != nil {
		t.Fatal(err)
	}
	if len(document.Nodes) != 1 || len(document.Nodes[0].Attempts) != 1 {
		t.Fatal("expected one exported model attempt")
	}
	return document.Nodes[0].Attempts[0].Usage
}
