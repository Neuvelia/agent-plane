package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentplane/internal/agent"
	"agentplane/internal/api"
	"agentplane/internal/domain/graph"
	"agentplane/internal/store"
)

// F3.3 T9: no answer shows a redacted value, and the adapters of `serve` hold.

func graphPathOf(t *testing.T, s store.Store, id string) string {
	t.Helper()
	manifest, err := s.ReadManifest(id)
	if err != nil {
		t.Fatal(err)
	}
	return manifest.GraphPath
}

// A graph file that no longer parses is described without its content, which
// the parser would quote, in part or whole.
func TestResumeOfAnUnparsedGraphQuotesNoContent(t *testing.T) {
	const value = "s3cr3t-value-41f0"
	broken := map[string]string{
		"unknown field":  value + ": true\n",
		"unknown anchor": "id: *" + value + "\n",
		"wrong type":     "schema_version: " + value + "\n",
		"scalar as map":  "schema_version: 0\nnodes: " + value + "\n",
		"syntax":         "schema_version: 0\nid: [" + value + "\n",
	}
	for name, text := range broken {
		t.Run(name, func(t *testing.T) {
			s, _, id := cutRun(t)
			t.Setenv("AP_BROKEN", value)
			editManifest(t, s, id, func(m map[string]any) { m["redact_env"] = []string{"AP_BROKEN"} })
			if err := os.WriteFile(graphPathOf(t, s, id), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			_, plain, errout := resumeCLI(t, s, id, "--retry", "b")
			_, document, _ := resumeCLI(t, s, id, "--retry", "b", "--json")
			served := serveStore(t, s, "--redact-env", "AP_BROKEN")
			answer := postResume(t, served, id, `{"retry":["b"]}`)
			if answer.Error.Code != "E_RESUME_GRAPH_CHANGED" || !strings.Contains(answer.Error.Message, "not a valid graph definition") {
				t.Fatalf("%d %s", answer.status, answer.body)
			}
			if shown := plain + errout + document + answer.body; strings.Contains(shown, value[:6]) {
				t.Fatalf("content of the graph file is shown: %s", shown)
			}
		})
	}
}

type stubAdapter struct{ agent.AgentAdapter }

// The recorded option is part of what the run was started with.
func TestAdapterWithAnotherOptionIsRefused(t *testing.T) {
	own := serveAdapters{
		bins:    adapterBins{"opencode": "/opt/opencode"},
		options: map[agent.AdapterID]string{"opencode": "provider/model-a"},
		built:   map[agent.AdapterID]agent.AgentAdapter{"opencode": stubAdapter{}},
	}
	starting := &graph.Definition{Nodes: map[string]graph.NodeDefinition{
		"agent": {Type: "agent", Config: map[string]any{"adapter": "opencode"}},
	}}
	recorded := []store.ManifestAdapter{{ID: "opencode", Binary: "/opt/opencode", Option: "provider/model-a"}}
	if err := refuseOtherAdapters(starting, own, recorded); err != nil {
		t.Fatal(err)
	}
	recorded[0].Option = "provider/model-b"
	if err := refuseOtherAdapters(starting, own, recorded); err == nil {
		t.Fatal("another option was accepted")
	}
}

// Diagnostics of the route hide the redactions of the run and of `serve`.
func TestResumeAPIMasksItsDiagnostics(t *testing.T) {
	const value = "diagnosed-value-77"
	invalid := &invalidResumedGraph{[]graph.Diagnostic{{Message: "bad " + value, Suggestion: "drop " + value, Location: graph.DiagnosticLocation{NodeID: value}}}}
	loaded := loadedResume{graph: resumedGraph{def: &graph.Definition{}}, launch: restoredLaunch{redactions: []string{value}}}
	var answer *api.StartError
	if !errors.As(resumeRefusalOf(context.Background(), loaded, invalid), &answer) || answer.Status != http.StatusUnprocessableEntity {
		t.Fatalf("%+v", answer)
	}
	data, err := json.Marshal(answer.Diagnostics)
	if err != nil || strings.Contains(string(data), value) || len(answer.Diagnostics) != 1 {
		t.Fatalf("%s %v", data, err)
	}
}

// The mode of `serve` is a ceiling over a weaker recorded one, without a
// warning: the manifest is as the run wrote it.
func TestServedSettingsKeepTheModeOfServe(t *testing.T) {
	host := &serveHost{config: serveRunOptions{policyMode: graph.PolicyModeEnforce}}
	launch := restoredLaunch{policyMode: graph.PolicyModeAudit, manifest: store.Manifest{GraphPath: filepath.Join(t.TempDir(), "g.yaml")}}
	host.settle(&launch, nil)
	if launch.policyMode != graph.PolicyModeEnforce || host.weakened {
		t.Fatalf("mode %q weakened=%v", launch.policyMode, host.weakened)
	}
}
