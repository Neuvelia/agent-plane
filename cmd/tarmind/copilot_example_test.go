package main

import (
	"os"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// roadmap: F1.2f-AC11
// The Copilot example is a template: only its placeholder workspace may be a
// configuration error, and environment_refs must not name a variable the
// adapter reserves (HOME, XDG_CONFIG_HOME, XDG_STATE_HOME, COPILOT_HOME, COPILOT_ALLOW_ALL), which would fail every run with
// copilot_environment.
func TestCopilotExampleOnlyReportsItsPlaceholderWorkspace(t *testing.T) {
	data, err := os.ReadFile("../../docs/examples/copilot-cli-agent.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "environment_refs: [COPILOT_GITHUB_TOKEN]") || !strings.Contains(string(data), "adapter: copilot") {
		t.Error("example must use adapter copilot with environment_refs exactly COPILOT_GITHUB_TOKEN")
	}
	def, err := yamlgraph.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	var errs, warns []string
	for _, d := range validateGraph(def).Diagnostics {
		line := d.Code + " " + d.Location.Path
		if d.Severity == graph.SeverityError {
			errs = append(errs, line)
		} else {
			warns = append(warns, line)
		}
	}
	wantErrs := []string{nodeConfigCode + " nodes.edit.config"}
	wantWarns := []string{
		"W_DECLARED_OUTPUT_UNUSED nodes.edit.outputs.changed_files",
		"W_DECLARED_OUTPUT_UNUSED nodes.edit.outputs.summary",
	}
	if strings.Join(errs, "|") != strings.Join(wantErrs, "|") {
		t.Errorf("errors %v, want %v", errs, wantErrs)
	}
	if strings.Join(warns, "|") != strings.Join(wantWarns, "|") {
		t.Errorf("warnings %v, want %v", warns, wantWarns)
	}
}
