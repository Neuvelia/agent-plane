package main

import (
	"bytes"
	"context"
	"flag"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/capability"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// fakeCopilotHelp lists the flags Copilot CLI detection requires. ASSUMED(spike):
// the real `copilot --help` text differs; detection checks flag names only.
const fakeCopilotHelp = "--prompt --output-format --allow-tool --deny-tool --disable-builtin-mcps --disallow-temp-dir --no-auto-update"

// copilotFixture is a Git workspace, an Agent+Shell graph and a fake POSIX
// Copilot CLI that edits actual.txt and reports a final JSON message.
func copilotFixture(t *testing.T) (graphPath, binary string) {
	t.Helper()
	testenv.RequireDarwinOrLinux(t, "the Copilot CLI adapter")
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "base"}} {
		testenv.RequireExecutable(t, "/usr/bin/git")
		c := exec.Command("/usr/bin/git", args...)
		c.Dir = dir
		if b, e := c.CombinedOutput(); e != nil {
			t.Fatalf("%v %s", e, b)
		}
	}
	binary = filepath.Join(t.TempDir(), "copilot")
	script := "#!/bin/sh\ncase \"$*\" in\n *--version*) echo '0.0.354'; exit;;\n *--help*) echo '" + fakeCopilotHelp + "'; exit;;\nesac\ncat >/dev/null\nprintf edited >actual.txt\n" +
		`printf '%s\n' '{"type":"session.start","data":{}}'` + "\n" +
		`printf '%s\n' '{"type":"assistant.message","data":{"content":"{\"summary\":\"done\",\"artifacts\":[]}"}}'` + "\n" +
		`printf '%s\n' '{"type":"session.idle","data":{}}'` + "\n"
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	graphPath = filepath.Join(t.TempDir(), "graph.yaml")
	graphText := "schema_version: 0\nid: copilot-cli-test\ninputs: {}\nnodes:\n  agent:\n    type: agent\n    config:\n      adapter: copilot\n      workspace: " + dir + "\n      task: edit\n    outputs:\n      summary: {type: string, required: true}\n  shell:\n    type: shell\n    config:\n      command: /usr/bin/printf\n      args: [shell]\n    outputs:\n      stdout: {type: string}\nedges: []\noutputs: {}\n"
	if err := os.WriteFile(graphPath, []byte(graphText), 0o600); err != nil {
		t.Fatal(err)
	}
	return graphPath, binary
}

// roadmap: F1.2f-AC1
func TestCLIExplicitCopilotAdapterAgentAndShell(t *testing.T) {
	path, binary := copilotFixture(t)
	var stdout, stderr bytes.Buffer
	code := runCommand(boundedContext(t), []string{"run", path, "--adapter", "copilot", "--copilot-bin", binary, "--json"}, &stdout, &stderr)
	if code != 0 || stderr.Len() != 0 || !strings.Contains(stdout.String(), `"type":"node_evidence"`) || !strings.Contains(stdout.String(), `"path":"actual.txt"`) || !strings.Contains(stdout.String(), `"adapter_id":"copilot"`) {
		t.Fatalf("code=%d stderr=%s stdout=%s", code, &stderr, &stdout)
	}
}

// roadmap: F1.2f-AC11
func TestCopilotAdapterRegistersNextToTheOthers(t *testing.T) {
	var choice adapterFlags
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	choice.register(fs, installedAdapters())
	args := []string{"--adapter", "codex", "--codex-bin", testenv.AbsPath("/opt/codex"), "--adapter", "claude", "--claude-bin", testenv.AbsPath("/opt/claude"), "--adapter", "cursor-agent", "--cursor-agent-bin", testenv.AbsPath("/opt/cursor"), "--adapter", "gemini", "--gemini-bin", testenv.AbsPath("/opt/gemini"), "--adapter", "copilot", "--copilot-bin", testenv.AbsPath("/opt/copilot")}
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	if err := choice.validate(); err != nil {
		t.Fatal(err)
	}
	adapters := choice.adapters()
	if len(adapters) != 5 || adapters["copilot"].ID() != "copilot" {
		t.Fatalf("adapters %v", adapters)
	}
}

func TestCLICopilotAdapterFlagValidation(t *testing.T) {
	for _, args := range [][]string{
		{"--adapter", "copilot"},
		{"--adapter", "copilot", "--copilot-bin", "relative"},
		{"--copilot-bin", "/absolute"},
		{"--adapter", "copilot", "--copilot-bin", "/absolute", "--adapter", "copilot"},
		{"--adapter", "github-copilot", "--copilot-bin", "/absolute"},
	} {
		var out, errout bytes.Buffer
		full := append([]string{"run", "unused"}, args...)
		full = append(full, "--json")
		if code := runCommand(context.Background(), full, &out, &errout); code != exitUsage {
			t.Errorf("args=%v code=%d %s", args, code, &out)
		}
	}
}

// roadmap: F1.2f-AC4
func TestCLIMissingCopilotBinaryIsNodeScopedAndNamesTheBinary(t *testing.T) {
	path, _ := copilotFixture(t)
	var out, errout bytes.Buffer
	code := runCommand(boundedContext(t), []string{"run", path, "--adapter", "copilot", "--copilot-bin", filepath.Join(t.TempDir(), "missing"), "--json"}, &out, &errout)
	if code != exitRun || !strings.Contains(out.String(), `"diagnostic_codes":["agent_unavailable"]`) || !strings.Contains(out.String(), "--copilot-bin is installed and runs") || strings.Contains(out.String(), `"type":"node_evidence"`) {
		t.Fatalf("code=%d %s %s", code, &out, &errout)
	}
}

// roadmap: F1.2f-AC4
func TestCopilotRemediesNameTheEntryPointFlags(t *testing.T) {
	if got := installedAdapters().cliRemedy("copilot"); !strings.Contains(got, "--adapter copilot --copilot-bin ABSOLUTE_PATH") || !strings.Contains(got, "GitHub Copilot CLI") {
		t.Fatalf("run remedy = %q", got)
	}
	if got := installedAdapters().registeredRemedy("copilot"); strings.Contains(got, "--adapter") || !strings.Contains(got, "--copilot-bin") {
		t.Fatalf("registered remedy = %q", got)
	}
	if got := installedAdapters().serveRemedy("copilot"); !strings.Contains(got, "started without --copilot-bin; in the desktop") {
		t.Fatalf("serve remedy = %q", got)
	}
}

func TestServeRejectsARelativeCopilotBinBeforeAnnouncing(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runCommand(context.Background(), []string{"serve", "--store-dir", t.TempDir(), "--copilot-bin", "copilot"}, &out, &errOut)
	if code != exitUsage || out.Len() != 0 || !strings.Contains(errOut.String(), "--copilot-bin must be an absolute path") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
}

// The copilot row is an adapter row whether or not a binary is configured: it
// is not in the PATH-only agent CLI table.
func TestServeCapabilityCopilotIsAnAdapterRow(t *testing.T) {
	posix := goruntime.GOOS == "linux" || goruntime.GOOS == "darwin"
	for name, bins := range map[string]adapterBins{
		"configured":     {copilotAdapterID: filepath.Join(t.TempDir(), "copilot")},
		"not configured": {},
	} {
		t.Run(name, func(t *testing.T) {
			r := capabilityDetector(bins, installedAdapters()).Detect(context.Background())
			var rows []capability.Tool
			for _, tool := range r.Tools {
				if tool.ID == "copilot" {
					rows = append(rows, tool)
				}
			}
			want := capability.StatusUnsupportedPlatform
			if posix {
				want = map[bool]capability.Status{true: capability.StatusMissing, false: capability.StatusNotConfigured}[len(bins) > 0]
			}
			if len(rows) != 1 || rows[0].Kind != "agent_adapter" || rows[0].Status != want {
				t.Fatalf("copilot rows %+v", rows)
			}
		})
	}
}

// roadmap: F1.2f-AC3
// The composition root hands the Copilot adapter the real user home, in which
// its configuration walk skips user-level entries (owner decision A).
func TestCopilotAdapterReceivesTheRealUserHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir reads it on Windows
	if got := newCopilotAdapter("/opt/copilot", "", sharedGitGuard).UserHome; got != home {
		t.Fatalf("UserHome = %q, want %q", got, home)
	}
}
