package main

import (
	"bytes"
	"context"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentplane/internal/agent"
)

// fakeCLIAdapter is a second adapter that exists only as a table row.
type fakeCLIAdapter struct{ binary string }

func (fakeCLIAdapter) ID() agent.AdapterID { return "fakecli" }
func (fakeCLIAdapter) Detect(context.Context) (agent.CapabilityReport, error) {
	return agent.CapabilityReport{}, nil // unavailable
}
func (fakeCLIAdapter) Execute(context.Context, agent.AgentExecutionInput) (agent.AgentExecutionOutput, error) {
	return agent.AgentExecutionOutput{}, nil
}

// withFakeRow registers the fake adapter through the table alone.
func withFakeRow(t *testing.T) {
	t.Helper()
	saved := adapterTable
	t.Cleanup(func() { adapterTable = saved })
	adapterTable = append(append([]adapterRow{}, saved...), adapterRow{
		id: "fakecli", display: "Fake",
		build: func(binary string) agent.AgentAdapter { return fakeCLIAdapter{binary: binary} },
	})
}

func fakeCLIGraphText(t *testing.T) string {
	t.Helper()
	return "schema_version: 0\nid: fake-cli\ninputs: {}\nnodes:\n  work:\n    type: agent\n    config:\n      adapter: fakecli\n      workspace: " + t.TempDir() + "\n      task: edit\n    outputs:\n      summary: {type: string, required: true}\nedges: []\noutputs: {}\n"
}

// A new adapter is one table row: its flags, validation and both remedies
// follow without touching executors.go.
func TestTableRowRegistersASecondAdapter(t *testing.T) {
	withFakeRow(t)
	var choice adapterFlags
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	choice.register(fs)
	if err := fs.Parse([]string{"--adapter", "fakecli", "--fakecli-bin", "/opt/fake"}); err != nil {
		t.Fatal(err)
	}
	if err := choice.validate(); err != nil {
		t.Fatal(err)
	}
	if adapters := choice.adapters(); len(adapters) != 1 || adapters["fakecli"].ID() != "fakecli" {
		t.Fatalf("adapters %v", adapters)
	}
	if got := choice.remedy("fakecli"); got != "check that the Fake CLI named by --fakecli-bin is installed and runs" {
		t.Fatalf("registered remedy = %q", got)
	}
	if got := cliAgentRemedy("fakecli"); got != "run with --adapter fakecli --fakecli-bin ABSOLUTE_PATH of the installed Fake CLI" {
		t.Fatalf("run remedy = %q", got)
	}
	if got := serveAgentRemedy("fakecli"); !strings.Contains(got, "agentplane run --adapter fakecli --fakecli-bin ABSOLUTE_PATH") {
		t.Fatalf("serve remedy = %q", got)
	}
	bad := adapterFlags{ids: inputFlags{"other"}}
	if err := bad.validate(); err == nil || !strings.Contains(err.Error(), "codex, claude, cursor-agent, gemini, opencode or fakecli") {
		t.Fatalf("validate error = %v", err)
	}
}

func TestTableRemediesReachRunAndServe(t *testing.T) {
	withFakeRow(t)
	text := fakeCLIGraphText(t)
	path := filepath.Join(t.TempDir(), "graph.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := runCommand(context.Background(), []string{"run", path, "--adapter", "fakecli", "--fakecli-bin", "/opt/fake", "--json"}, &stdout, &stderr)
	if code != exitRun || !strings.Contains(stdout.String(), "--fakecli-bin is installed and runs") {
		t.Fatalf("run: code=%d %s %s", code, &stdout, &stderr)
	}
	def := parseGraphText(t, text)
	_, err := serveExecutor(def).ExecuteNode(context.Background(), "work", def.Nodes["work"], nil)
	if err == nil || !strings.Contains(err.Error(), "agentplane run --adapter fakecli --fakecli-bin ABSOLUTE_PATH") {
		t.Fatalf("serve error = %v", err)
	}
}
