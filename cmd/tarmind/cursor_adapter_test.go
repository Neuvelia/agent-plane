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

// fakeCursorHelp lists the flags Cursor CLI detection requires. ASSUMED(spike):
// the real `cursor-agent --help` text differs; detection checks flag names only.
const fakeCursorHelp = "--print --output-format --force --trust --sandbox"

// cursorFixture is a Git workspace, an Agent+Shell graph and a fake POSIX
// Cursor CLI that edits actual.txt and reports a final JSON message.
func cursorFixture(t *testing.T) (graphPath, binary string) {
	t.Helper()
	testenv.RequireDarwinOrLinux(t, "the Cursor CLI adapter")
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "base"}} {
		testenv.RequireExecutable(t, "/usr/bin/git")
		c := exec.Command("/usr/bin/git", args...)
		c.Dir = dir
		if b, e := c.CombinedOutput(); e != nil {
			t.Fatalf("%v %s", e, b)
		}
	}
	binary = filepath.Join(t.TempDir(), "cursor-agent")
	script := "#!/bin/sh\ncase \"$*\" in\n *--version*) echo '2025.10.02-abc123'; exit;;\n *--help*) echo '" + fakeCursorHelp + "'; exit;;\nesac\ncat >/dev/null\nprintf edited >actual.txt\n" +
		`printf '%s\n' '{"type":"system","subtype":"init"}'` + "\n" +
		`printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"result":"{\"summary\":\"done\",\"artifacts\":[]}"}'` + "\n"
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	graphPath = filepath.Join(t.TempDir(), "graph.yaml")
	graphText := "schema_version: 0\nid: cursor-cli-test\ninputs: {}\nnodes:\n  agent:\n    type: agent\n    config:\n      adapter: cursor-agent\n      workspace: " + dir + "\n      task: edit\n    outputs:\n      summary: {type: string, required: true}\n  shell:\n    type: shell\n    config:\n      command: /usr/bin/printf\n      args: [shell]\n    outputs:\n      stdout: {type: string}\nedges: []\noutputs: {}\n"
	if err := os.WriteFile(graphPath, []byte(graphText), 0o600); err != nil {
		t.Fatal(err)
	}
	return graphPath, binary
}

// roadmap: F1.2d-AC1
func TestCLIExplicitCursorAdapterAgentAndShell(t *testing.T) {
	path, binary := cursorFixture(t)
	var stdout, stderr bytes.Buffer
	code := runCommand(boundedContext(t), []string{"run", path, "--adapter", "cursor-agent", "--cursor-agent-bin", binary, "--json"}, &stdout, &stderr)
	if code != 0 || stderr.Len() != 0 || !strings.Contains(stdout.String(), `"type":"node_evidence"`) || !strings.Contains(stdout.String(), `"path":"actual.txt"`) || !strings.Contains(stdout.String(), `"adapter_id":"cursor-agent"`) {
		t.Fatalf("code=%d stderr=%s stdout=%s", code, &stderr, &stdout)
	}
}

func TestCursorAdapterRegistersNextToTheOthers(t *testing.T) {
	var choice adapterFlags
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	choice.register(fs, installedAdapters())
	args := []string{"--adapter", "codex", "--codex-bin", testenv.AbsPath("/opt/codex"), "--adapter", "claude", "--claude-bin", testenv.AbsPath("/opt/claude"), "--adapter", "cursor-agent", "--cursor-agent-bin", testenv.AbsPath("/opt/agent")}
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	if err := choice.validate(); err != nil {
		t.Fatal(err)
	}
	adapters := choice.adapters()
	if len(adapters) != 3 || adapters["cursor-agent"].ID() != "cursor-agent" {
		t.Fatalf("adapters %v", adapters)
	}
}

func TestCLICursorAdapterFlagValidation(t *testing.T) {
	for _, args := range [][]string{
		{"--adapter", "cursor-agent"},
		{"--adapter", "cursor-agent", "--cursor-agent-bin", "relative"},
		{"--cursor-agent-bin", "/absolute"},
		{"--adapter", "cursor-agent", "--cursor-agent-bin", "/absolute", "--adapter", "cursor-agent"},
		{"--adapter", "cursor", "--cursor-agent-bin", "/absolute"},
	} {
		var out, errout bytes.Buffer
		full := append([]string{"run", "unused"}, args...)
		full = append(full, "--json")
		if code := runCommand(context.Background(), full, &out, &errout); code != exitUsage {
			t.Errorf("args=%v code=%d %s", args, code, &out)
		}
	}
}

// roadmap: F1.2d-AC4
func TestCLIMissingCursorBinaryIsNodeScopedAndNamesTheBinary(t *testing.T) {
	path, _ := cursorFixture(t)
	var out, errout bytes.Buffer
	code := runCommand(boundedContext(t), []string{"run", path, "--adapter", "cursor-agent", "--cursor-agent-bin", filepath.Join(t.TempDir(), "missing"), "--json"}, &out, &errout)
	if code != exitRun || !strings.Contains(out.String(), `"diagnostic_codes":["agent_unavailable"]`) || !strings.Contains(out.String(), "--cursor-agent-bin is installed and runs") || strings.Contains(out.String(), `"type":"node_evidence"`) {
		t.Fatalf("code=%d %s %s", code, &out, &errout)
	}
}

// roadmap: F1.2d-AC4
func TestCursorRemediesNameTheEntryPointFlags(t *testing.T) {
	if got := installedAdapters().cliRemedy("cursor-agent"); !strings.Contains(got, "--adapter cursor-agent --cursor-agent-bin ABSOLUTE_PATH") {
		t.Fatalf("run remedy = %q", got)
	}
	if got := installedAdapters().registeredRemedy("cursor-agent"); strings.Contains(got, "--adapter") || !strings.Contains(got, "--cursor-agent-bin") {
		t.Fatalf("registered remedy = %q", got)
	}
	if got := installedAdapters().serveRemedy("cursor-agent"); !strings.Contains(got, "started without --cursor-agent-bin; in the desktop") {
		t.Fatalf("serve remedy = %q", got)
	}
}

func TestServeRejectsARelativeCursorBinBeforeAnnouncing(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runCommand(context.Background(), []string{"serve", "--store-dir", t.TempDir(), "--cursor-agent-bin", "cursor-agent"}, &out, &errOut)
	if code != exitUsage || out.Len() != 0 || !strings.Contains(errOut.String(), "--cursor-agent-bin must be an absolute path") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
}

func TestServeCapabilityCursorBecomesAnAdapterRowWhenConfigured(t *testing.T) {
	r := capabilityDetector(adapterBins{cursorAdapterID: filepath.Join(t.TempDir(), "cursor-agent")}, installedAdapters()).Detect(context.Background())
	var rows []capability.Tool
	for _, tool := range r.Tools {
		if tool.ID == "cursor-agent" {
			rows = append(rows, tool)
		}
	}
	posix := goruntime.GOOS == "linux" || goruntime.GOOS == "darwin"
	want := map[bool]capability.Status{true: capability.StatusMissing, false: capability.StatusUnsupportedPlatform}[posix]
	if len(rows) != 1 || rows[0].Kind != "agent_adapter" || rows[0].Status != want {
		t.Fatalf("cursor-agent rows %+v", rows)
	}
}

// roadmap: F1.2d-AC3
// The composition root hands the Cursor adapter the real user home, in which
// its workspace-configuration walk skips user-level entries (owner decision A).
func TestCursorAdapterReceivesTheRealUserHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir reads it on Windows
	if got := newCursorAdapter("/opt/cursor-agent", "", sharedGitGuard).UserHome; got != home {
		t.Fatalf("UserHome = %q, want %q", got, home)
	}
}
