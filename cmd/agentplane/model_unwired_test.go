package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The parts of the model adapter are not wired: no flag configures it and no
// graph reaches it (F1.6b slice 3). Remove this test with the wiring.
func TestCLIModelAdapterIsNotWired(t *testing.T) {
	path := filepath.Join(t.TempDir(), "graph.yaml")
	graph := "schema_version: 0\nid: model\ninputs: {}\nnodes:\n  work:\n    type: agent\n    config:\n      adapter: model\n      workspace: '" + t.TempDir() +
		"'\n      task: edit\n    outputs:\n      summary: {type: string}\nedges: []\noutputs: {}\n"
	if err := os.WriteFile(path, []byte(graph), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"run", path, "--adapter", "model", "--json"},
		{"run", path, "--model-endpoint", "local=http://127.0.0.1:1", "--json"},
		{"run", path, "--model-endpoint-key", "local=env/KEY", "--json"},
	} {
		var out, errout bytes.Buffer
		if code := runCommand(context.Background(), args, &out, &errout); code != exitUsage {
			t.Errorf("args=%v code=%d %s%s", args, code, &out, &errout)
		}
	}
	var out, errout bytes.Buffer
	code := runCommand(context.Background(), []string{"run", path, "--json"}, &out, &errout)
	if code == exitOK || !strings.Contains(out.String()+errout.String(), "is not registered in this runner") || strings.Contains(out.String(), `"type":"node_evidence"`) || strings.Contains(out.String(), `"type":"attempt_succeeded"`) {
		t.Fatalf("code=%d %s%s", code, &out, &errout)
	}
}
