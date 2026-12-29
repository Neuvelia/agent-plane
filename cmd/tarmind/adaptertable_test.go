package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/testenv"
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

// tableWithFakeRow is the production table plus the fake adapter, built for
// this test only: the production table is never modified.
func tableWithFakeRow() adapterTable {
	return append(installedAdapters(), adapterRow{
		id: "fakecli", display: "Fake",
		build:     func(binary string, _ gitGuardFactory) agent.AgentAdapter { return fakeCLIAdapter{binary: binary} },
		unguarded: "test fake: it runs no process",
	})
}

func fakeCLIGraphText(t *testing.T) string {
	t.Helper()
	return "schema_version: 0\nid: fake-cli\ninputs: {}\nnodes:\n  work:\n    type: agent\n    config:\n      adapter: fakecli\n      workspace: " + t.TempDir() + "\n      task: edit\n    outputs:\n      summary: {type: string, required: true}\nedges: []\noutputs: {}\n"
}

// A new adapter is one table row: its flags, validation and both remedies
// follow without touching executors.go.
func TestTableRowRegistersASecondAdapter(t *testing.T) {
	table := tableWithFakeRow()
	var choice adapterFlags
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	choice.register(fs, table)
	if err := fs.Parse([]string{"--adapter", "fakecli", "--fakecli-bin", testenv.AbsPath("/opt/fake")}); err != nil {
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
	if got := table.cliRemedy("fakecli"); got != "run with --adapter fakecli --fakecli-bin ABSOLUTE_PATH of the installed Fake CLI" {
		t.Fatalf("run remedy = %q", got)
	}
	if got := table.serveRemedy("fakecli"); !strings.Contains(got, "started without --fakecli-bin; in the desktop, choose the Fake CLI in Settings, Agents") {
		t.Fatalf("serve remedy = %q", got)
	}
	bad := adapterFlags{ids: inputFlags{"other"}, table: table}
	if err := bad.validate(); err == nil || !strings.Contains(err.Error(), "codex, claude, cursor-agent, gemini, grok, copilot, opencode or fakecli") {
		t.Fatalf("validate error = %v", err)
	}
}

func TestTableRemediesReachRunAndServe(t *testing.T) {
	table := tableWithFakeRow()
	text := fakeCLIGraphText(t)
	def := parseGraphText(t, text)
	// `run` composes its executor from the parsed choice exactly like this.
	var choice adapterFlags
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	choice.register(fs, table)
	if err := fs.Parse([]string{"--adapter", "fakecli", "--fakecli-bin", testenv.AbsPath("/opt/fake")}); err != nil {
		t.Fatal(err)
	}
	run := nodeExecutor{agents: agent.Executor{Adapters: choice.adapters(), Remedy: choice.remedy}}
	if _, err := run.ExecuteNode(context.Background(), "work", def.Nodes["work"], nil); err == nil || !strings.Contains(err.Error(), "--fakecli-bin is installed and runs") {
		t.Fatalf("run error = %v", err)
	}
	_, err := serveExecutor(def, serveAdapters{table: table}, proctree.Policy{}, processRecorders{}).ExecuteNode(context.Background(), "work", def.Nodes["work"], nil)
	if err == nil || !strings.Contains(err.Error(), "started without --fakecli-bin; in the desktop, choose the Fake CLI in Settings, Agents") {
		t.Fatalf("serve error = %v", err)
	}
}

var errTestGuard = errors.New("test guard refused")

// optionSamples holds a valid value for each row option flag, so a row with an
// option is checked through the builder `run` uses.
var optionSamples = map[string]string{"opencode-model": "anthropic/test-model"}

// runBuilder is the builder `run` uses for row: its option's builder with a
// sample value when it has one.
func runBuilder(t *testing.T, row adapterRow) func(string, gitGuardFactory) agent.AgentAdapter {
	t.Helper()
	if row.option == nil {
		return row.build
	}
	sample, ok := optionSamples[row.option.flag]
	if !ok {
		t.Fatalf("no sample value for --%s", row.option.flag)
	}
	return func(binary string, guard gitGuardFactory) agent.AgentAdapter {
		return row.option.build(binary, sample, guard)
	}
}

// roadmap: F1.2b-AC3
// Every production row whose adapter must use the shared Git guard (ADR-0051
// §4) does: its adapter calls the guard it was built with before the process
// starts, so a guard failure stops Execute even though the binary does not
// exist. A new row passes only by wiring the guard or by stating why not.
func TestGuardedAdapterRowsRunTheSharedGitGuard(t *testing.T) {
	workspace := scanRepo(t)
	missing := filepath.Join(t.TempDir(), "missing-cli")
	refuse := func(context.Context, string) (agent.GitGuard, error) { return nil, errTestGuard }
	for _, row := range adaptersWithin(tempRoot(t)) {
		t.Run(string(row.id), func(t *testing.T) {
			if row.unguarded != "" {
				t.Skipf("unguarded: %s", row.unguarded)
			}
			_, err := runBuilder(t, row)(missing, refuse).Execute(context.Background(), agent.AgentExecutionInput{Workspace: workspace, Task: "t"})
			if !errors.Is(err, errTestGuard) {
				t.Fatalf("adapter %s did not run the Git guard before its process: %v", row.id, err)
			}
		})
	}
}
