package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"agentplane/internal/adapter/yamlgraph"
	"agentplane/internal/domain/events"
	"agentplane/internal/store"
	"agentplane/internal/testenv"
)

const snapshotGraphOriginal = `schema_version: 0
id: snapshot-test
inputs: {}
nodes:
  say:
    type: shell
    config: {command: /usr/bin/printf, args: ["original"]}
    outputs:
      stdout: {type: string}
edges: []
outputs: {}
`

const snapshotGraphChanged = `schema_version: 0
id: snapshot-test
inputs: {}
nodes:
  say:
    type: shell
    config: {command: /usr/bin/printf, args: ["changed"]}
    outputs:
      stdout: {type: string}
  extra:
    type: shell
    config: {command: /usr/bin/printf, args: ["added"]}
    outputs:
      stdout: {type: string}
edges: []
outputs: {}
`

func semanticVersionOf(t *testing.T, text string) string {
	t.Helper()
	def, err := yamlgraph.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	version, err := yamlgraph.SemanticVersion(def)
	if err != nil {
		t.Fatal(err)
	}
	return version
}

// roadmap: F3.6-AC1
func TestStoredRunKeepsItsGraphSnapshotAfterTheFileChanges(t *testing.T) {
	testenv.RequireExecutable(t, "/usr/bin/printf")
	dir := t.TempDir()
	path := filepath.Join(t.TempDir(), "graph.yaml")
	if err := os.WriteFile(path, []byte(snapshotGraphOriginal), 0o600); err != nil {
		t.Fatal(err)
	}
	var live struct {
		RunID string `json:"run_id"`
	}
	code, out, errout := cli(t, "run", path, "--store-dir", dir, "--json")
	if code != 0 {
		t.Fatalf("code=%d stdout=%s stderr=%s", code, out, errout)
	}
	if err := json.Unmarshal([]byte(out), &live); err != nil || live.RunID == "" {
		t.Fatalf("run output: %v %s", err, out)
	}

	// The author edits the graph file after the run: another command and node.
	if err := os.WriteFile(path, []byte(snapshotGraphChanged), 0o600); err != nil {
		t.Fatal(err)
	}

	record, err := store.Store{Dir: dir}.Read(live.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if string(record.Graph) != snapshotGraphOriginal {
		t.Fatalf("the stored snapshot changed with the file:\n%s", record.Graph)
	}
	wantVersion, changedVersion := semanticVersionOf(t, snapshotGraphOriginal), semanticVersionOf(t, snapshotGraphChanged)
	if wantVersion == changedVersion {
		t.Fatal("the edit did not change the semantic version; the test proves nothing")
	}
	started := record.Events[0]
	if started.Type != events.RunStarted || started.GraphVersion != wantVersion {
		t.Fatalf("run_started graph_version = %q, want the original file's %q", started.GraphVersion, wantVersion)
	}
	if started.GraphVersion == changedVersion {
		t.Fatal("run_started points at the changed file's version")
	}

	code, showOut, errout := cli(t, "runs", "show", live.RunID, "--store-dir", dir, "--json")
	if code != 0 {
		t.Fatalf("runs show: code=%d %s", code, errout)
	}
	var shown struct {
		Events []events.Event `json:"events"`
	}
	if err := json.Unmarshal([]byte(showOut), &shown); err != nil || len(shown.Events) == 0 {
		t.Fatalf("runs show: %v %s", err, showOut)
	}
	for _, e := range shown.Events {
		if e.GraphVersion != wantVersion {
			t.Fatalf("event %d carries graph_version %q, want %q", e.Sequence, e.GraphVersion, wantVersion)
		}
	}
}
