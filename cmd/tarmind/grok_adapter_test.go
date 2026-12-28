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

// fakeGrokHelp lists the flags Grok Build detection requires. ASSUMED(spike):
// the real `grok --help` text differs; detection checks flag names only.
const fakeGrokHelp = "-p --output-format --json-schema --permission-mode --sandbox --max-turns --tools --no-telemetry"

// grokFixture is a Git workspace, an Agent+Shell graph and a fake POSIX
// Grok CLI that edits actual.txt and reports a final JSON message.
func grokFixture(t *testing.T) (graphPath, binary string) {
	t.Helper()
	testenv.RequireDarwinOrLinux(t, "the Grok Build adapter")
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "base"}} {
		testenv.RequireExecutable(t, "/usr/bin/git")
		c := exec.Command("/usr/bin/git", args...)
		c.Dir = dir
		if b, e := c.CombinedOutput(); e != nil {
			t.Fatalf("%v %s", e, b)
		}
	}
	binary = filepath.Join(t.TempDir(), "grok")
	script := "#!/bin/sh\ncase \"$*\" in\n *--version*) echo 'grok 1.0.92'; exit;;\n *--help*) echo '" + fakeGrokHelp + "'; exit;;\nesac\ncat >/dev/null\nprintf edited >actual.txt\n" +
		`printf '%s\n' '{"type":"system","subtype":"init"}'` + "\n" +
		`printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"structured_output":{"summary":"done","artifacts":[]}}'` + "\n"
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	graphPath = filepath.Join(t.TempDir(), "graph.yaml")
	graphText := "schema_version: 0\nid: grok-build-test\ninputs: {}\nnodes:\n  agent:\n    type: agent\n    config:\n      adapter: grok\n      workspace: " + dir + "\n      task: edit\n    outputs:\n      summary: {type: string, required: true}\n  shell:\n    type: shell\n    config:\n      command: /usr/bin/printf\n      args: [shell]\n    outputs:\n      stdout: {type: string}\nedges: []\noutputs: {}\n"
	if err := os.WriteFile(graphPath, []byte(graphText), 0o600); err != nil {
		t.Fatal(err)
	}
	return graphPath, binary
}

// roadmap: F1.2e-AC1
func TestCLIExplicitGrokAdapterAgentAndShell(t *testing.T) {
	path, binary := grokFixture(t)
	var stdout, stderr bytes.Buffer
	code := runCommand(boundedContext(t), []string{"run", path, "--adapter", "grok", "--grok-bin", binary, "--json"}, &stdout, &stderr)
	if code != 0 || stderr.Len() != 0 || !strings.Contains(stdout.String(), `"type":"node_evidence"`) || !strings.Contains(stdout.String(), `"path":"actual.txt"`) || !strings.Contains(stdout.String(), `"adapter_id":"grok"`) {
		t.Fatalf("code=%d stderr=%s stdout=%s", code, &stderr, &stdout)
	}
}

func TestGrokAdapterRegistersNextToTheOthers(t *testing.T) {
	var choice adapterFlags
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	choice.register(fs, installedAdapters())
	args := []string{"--adapter", "codex", "--codex-bin", testenv.AbsPath("/opt/codex"), "--adapter", "claude", "--claude-bin", testenv.AbsPath("/opt/claude"), "--adapter", "cursor-agent", "--cursor-agent-bin", testenv.AbsPath("/opt/cursor"), "--adapter", "gemini", "--gemini-bin", testenv.AbsPath("/opt/gemini"), "--adapter", "grok", "--grok-bin", testenv.AbsPath("/opt/grok")}
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	if err := choice.validate(); err != nil {
		t.Fatal(err)
	}
	adapters := choice.adapters()
	if len(adapters) != 5 || adapters["grok"].ID() != "grok" {
		t.Fatalf("adapters %v", adapters)
	}
}

func TestCLIGrokAdapterFlagValidation(t *testing.T) {
	for _, args := range [][]string{
		{"--adapter", "grok"},
		{"--adapter", "grok", "--grok-bin", "relative"},
		{"--grok-bin", "/absolute"},
		{"--adapter", "grok", "--grok-bin", "/absolute", "--adapter", "grok"},
		{"--adapter", "grok-build", "--grok-bin", "/absolute"},
	} {
		var out, errout bytes.Buffer
		full := append([]string{"run", "unused"}, args...)
		full = append(full, "--json")
		if code := runCommand(context.Background(), full, &out, &errout); code != exitUsage {
			t.Errorf("args=%v code=%d %s", args, code, &out)
		}
	}
}

// roadmap: F1.2e-AC4
func TestCLIMissingGrokBinaryIsNodeScopedAndNamesTheBinary(t *testing.T) {
	path, _ := grokFixture(t)
	var out, errout bytes.Buffer
	code := runCommand(boundedContext(t), []string{"run", path, "--adapter", "grok", "--grok-bin", filepath.Join(t.TempDir(), "missing"), "--json"}, &out, &errout)
	if code != exitRun || !strings.Contains(out.String(), `"diagnostic_codes":["agent_unavailable"]`) || !strings.Contains(out.String(), "--grok-bin is installed and runs") || strings.Contains(out.String(), `"type":"node_evidence"`) {
		t.Fatalf("code=%d %s %s", code, &out, &errout)
	}
}

// roadmap: F1.2e-AC4
func TestGrokRemediesNameTheEntryPointFlags(t *testing.T) {
	if got := installedAdapters().cliRemedy("grok"); !strings.Contains(got, "--adapter grok --grok-bin ABSOLUTE_PATH") {
		t.Fatalf("run remedy = %q", got)
	}
	if got := installedAdapters().registeredRemedy("grok"); strings.Contains(got, "--adapter") || !strings.Contains(got, "--grok-bin") {
		t.Fatalf("registered remedy = %q", got)
	}
	if got := installedAdapters().serveRemedy("grok"); !strings.Contains(got, "started without --grok-bin; in the desktop") {
		t.Fatalf("serve remedy = %q", got)
	}
}

func TestServeRejectsARelativeGrokBinBeforeAnnouncing(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runCommand(context.Background(), []string{"serve", "--store-dir", t.TempDir(), "--grok-bin", "grok"}, &out, &errOut)
	if code != exitUsage || out.Len() != 0 || !strings.Contains(errOut.String(), "--grok-bin must be an absolute path") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
}

func TestServeCapabilityGrokBecomesAnAdapterRowWhenConfigured(t *testing.T) {
	r := capabilityDetector(adapterBins{grokAdapterID: filepath.Join(t.TempDir(), "grok")}, installedAdapters()).Detect(context.Background())
	var rows []capability.Tool
	for _, tool := range r.Tools {
		if tool.ID == "grok" {
			rows = append(rows, tool)
		}
	}
	posix := goruntime.GOOS == "linux" || goruntime.GOOS == "darwin"
	want := map[bool]capability.Status{true: capability.StatusMissing, false: capability.StatusUnsupportedPlatform}[posix]
	if len(rows) != 1 || rows[0].Kind != "agent_adapter" || rows[0].Status != want {
		t.Fatalf("grok rows %+v", rows)
	}
}

// roadmap: F1.2e-AC3
// The composition root hands the Grok adapter the real user home, in which
// its configuration walk skips user-level entries (owner decision A).
func TestGrokAdapterReceivesTheRealUserHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir reads it on Windows
	if got := newGrokAdapter("/opt/grok", "", sharedGitGuard).UserHome; got != home {
		t.Fatalf("UserHome = %q, want %q", got, home)
	}
}
