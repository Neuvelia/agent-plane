package main

import (
	"os"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// roadmap: F1.2c-AC11
// The Gemini example is a template: only its placeholder workspace may be a
// configuration error, and environment_refs must not name a variable the
// adapter reserves (HOME, GEMINI_CLI_HOME, GEMINI_CLI_SYSTEM_SETTINGS_PATH), which would fail every run with
// gemini_environment.
func TestGeminiExampleOnlyReportsItsPlaceholderWorkspace(t *testing.T) {
	data, err := os.ReadFile("../../docs/examples/gemini-cli-agent.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "environment_refs: [GEMINI_API_KEY]") || !strings.Contains(string(data), "adapter: gemini") {
		t.Error("example must use adapter gemini with environment_refs exactly GEMINI_API_KEY")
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
