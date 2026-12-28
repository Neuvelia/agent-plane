package main

import (
	"os"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// roadmap: F1.2g-AC11
// The OpenCode example is a template: only its placeholder workspace may be a
// configuration error, and environment_refs must not name a variable the
// adapter reserves (HOME, OPENCODE_* and XDG_*), which would fail every run with
// opencode_environment.
func TestOpenCodeExampleOnlyReportsItsPlaceholderWorkspace(t *testing.T) {
	data, err := os.ReadFile("../../docs/examples/opencode-agent.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "environment_refs: [ANTHROPIC_API_KEY]") || !strings.Contains(string(data), "adapter: opencode") {
		t.Error("example must use adapter opencode with environment_refs exactly ANTHROPIC_API_KEY")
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
