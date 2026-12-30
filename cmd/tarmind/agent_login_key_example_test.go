package main

import (
	"os"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// The login key example is a template: its placeholder workspace is its only
// configuration error, and the key comes from secret_env alone.
func TestLoginKeyExampleOnlyReportsItsPlaceholderWorkspace(t *testing.T) {
	data, err := os.ReadFile("../../docs/examples/agent-login-key.yaml")
	if err != nil {
		t.Fatal(err)
	}
	def, err := yamlgraph.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	var errs []string
	for _, d := range validateGraph(def).Diagnostics {
		if d.Severity == graph.SeverityError {
			errs = append(errs, d.Code+" "+d.Location.Path)
		}
	}
	if want := nodeConfigCode + " nodes.edit.config"; strings.Join(errs, "|") != want {
		t.Errorf("errors %v, want %s", errs, want)
	}
	plan := graph.PlanSecrets(def)
	if got := strings.Join(plan.Assigned(), " "); got != "login" {
		t.Errorf("assigned secrets %q", got)
	}
	if def.Nodes["edit"].Config["environment_refs"] != nil {
		t.Error("the example must not also name the key in environment_refs")
	}
}
