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

// fakeGeminiHelp lists the flags Gemini CLI detection requires. ASSUMED(spike):
// the real `gemini --help` text differs; detection checks flag names only.
const fakeGeminiHelp = "--prompt --output-format --approval-mode --extensions"

// geminiFixture is a Git workspace, an Agent+Shell graph and a fake POSIX
// Gemini CLI that edits actual.txt and reports a final JSON message.
func geminiFixture(t *testing.T) (graphPath, binary string) {
	t.Helper()
	testenv.RequireDarwinOrLinux(t, "the Gemini CLI adapter")
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "base"}} {
		testenv.RequireExecutable(t, "/usr/bin/git")
		c := exec.Command("/usr/bin/git", args...)
		c.Dir = dir
		if b, e := c.CombinedOutput(); e != nil {
			t.Fatalf("%v %s", e, b)
		}
	}
	binary = filepath.Join(t.TempDir(), "gemini")
	script := "#!/bin/sh\ncase \"$*\" in\n *--version*) echo '0.20.0'; exit;;\n *--help*) echo '" + fakeGeminiHelp + "'; exit;;\nesac\ncat >/dev/null\nprintf edited >actual.txt\n" +
		`printf '%s\n' '{"type":"init"}'` + "\n" +
		`printf '%s\n' '{"type":"message","role":"assistant","content":"{\"summary\":\"done\",\"artifacts\":[]}"}'` + "\n" +
		`printf '%s\n' '{"type":"result","status":"success"}'` + "\n"
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	graphPath = filepath.Join(t.TempDir(), "graph.yaml")
	graphText := "schema_version: 0\nid: gemini-cli-test\ninputs: {}\nnodes:\n  agent:\n    type: agent\n    config:\n      adapter: gemini\n      workspace: " + dir + "\n      task: edit\n    outputs:\n      summary: {type: string, required: true}\n  shell:\n    type: shell\n    config:\n      command: /usr/bin/printf\n      args: [shell]\n    outputs:\n      stdout: {type: string}\nedges: []\noutputs: {}\n"
	if err := os.WriteFile(graphPath, []byte(graphText), 0o600); err != nil {
		t.Fatal(err)
	}
	return graphPath, binary
}

// roadmap: F1.2c-AC1
func TestCLIExplicitGeminiAdapterAgentAndShell(t *testing.T) {
	path, binary := geminiFixture(t)
	var stdout, stderr bytes.Buffer
	code := runCommand(boundedContext(t), []string{"run", path, "--adapter", "gemini", "--gemini-bin", binary, "--json"}, &stdout, &stderr)
	if code != 0 || stderr.Len() != 0 || !strings.Contains(stdout.String(), `"type":"node_evidence"`) || !strings.Contains(stdout.String(), `"path":"actual.txt"`) || !strings.Contains(stdout.String(), `"adapter_id":"gemini"`) {
		t.Fatalf("code=%d stderr=%s stdout=%s", code, &stderr, &stdout)
	}
}

// roadmap: F1.2c-AC11
// The Gemini row registers next to every other adapter without changing them.
func TestGeminiAdapterRegistersNextToTheOthers(t *testing.T) {
	var choice adapterFlags
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	choice.register(fs, installedAdapters())
	args := []string{"--adapter", "codex", "--codex-bin", testenv.AbsPath("/opt/codex"), "--adapter", "claude", "--claude-bin", testenv.AbsPath("/opt/claude"), "--adapter", "cursor-agent", "--cursor-agent-bin", testenv.AbsPath("/opt/cursor"), "--adapter", "gemini", "--gemini-bin", testenv.AbsPath("/opt/gemini")}
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	if err := choice.validate(); err != nil {
		t.Fatal(err)
	}
	adapters := choice.adapters()
	if len(adapters) != 4 || adapters["gemini"].ID() != "gemini" {
		t.Fatalf("adapters %v", adapters)
	}
}

func TestCLIGeminiAdapterFlagValidation(t *testing.T) {
	for _, args := range [][]string{
		{"--adapter", "gemini"},
		{"--adapter", "gemini", "--gemini-bin", "relative"},
		{"--gemini-bin", "/absolute"},
		{"--adapter", "gemini", "--gemini-bin", "/absolute", "--adapter", "gemini"},
		{"--adapter", "gemini-cli", "--gemini-bin", "/absolute"},
	} {
		var out, errout bytes.Buffer
		full := append([]string{"run", "unused"}, args...)
		full = append(full, "--json")
		if code := runCommand(context.Background(), full, &out, &errout); code != exitUsage {
			t.Errorf("args=%v code=%d %s", args, code, &out)
		}
	}
}

// roadmap: F1.2c-AC4
func TestCLIMissingGeminiBinaryIsNodeScopedAndNamesTheBinary(t *testing.T) {
	path, _ := geminiFixture(t)
	var out, errout bytes.Buffer
	code := runCommand(boundedContext(t), []string{"run", path, "--adapter", "gemini", "--gemini-bin", filepath.Join(t.TempDir(), "missing"), "--json"}, &out, &errout)
	if code != exitRun || !strings.Contains(out.String(), `"diagnostic_codes":["agent_unavailable"]`) || !strings.Contains(out.String(), "--gemini-bin is installed and runs") || strings.Contains(out.String(), `"type":"node_evidence"`) {
		t.Fatalf("code=%d %s %s", code, &out, &errout)
	}
}

// roadmap: F1.2c-AC4
func TestGeminiRemediesNameTheEntryPointFlags(t *testing.T) {
	if got := installedAdapters().cliRemedy("gemini"); !strings.Contains(got, "--adapter gemini --gemini-bin ABSOLUTE_PATH") {
		t.Fatalf("run remedy = %q", got)
	}
	if got := installedAdapters().registeredRemedy("gemini"); strings.Contains(got, "--adapter") || !strings.Contains(got, "--gemini-bin") {
		t.Fatalf("registered remedy = %q", got)
	}
	if got := installedAdapters().serveRemedy("gemini"); !strings.Contains(got, "started without --gemini-bin; in the desktop") {
		t.Fatalf("serve remedy = %q", got)
	}
}

func TestServeRejectsARelativeGeminiBinBeforeAnnouncing(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runCommand(context.Background(), []string{"serve", "--store-dir", t.TempDir(), "--gemini-bin", "gemini"}, &out, &errOut)
	if code != exitUsage || out.Len() != 0 || !strings.Contains(errOut.String(), "--gemini-bin must be an absolute path") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
}

func TestServeCapabilityGeminiBecomesAnAdapterRowWhenConfigured(t *testing.T) {
	r := capabilityDetector(adapterBins{geminiAdapterID: filepath.Join(t.TempDir(), "gemini")}, installedAdapters()).Detect(context.Background())
	var rows []capability.Tool
	for _, tool := range r.Tools {
		if tool.ID == "gemini" {
			rows = append(rows, tool)
		}
	}
	posix := goruntime.GOOS == "linux" || goruntime.GOOS == "darwin"
	want := map[bool]capability.Status{true: capability.StatusMissing, false: capability.StatusUnsupportedPlatform}[posix]
	if len(rows) != 1 || rows[0].Kind != "agent_adapter" || rows[0].Status != want {
		t.Fatalf("gemini rows %+v", rows)
	}
}

// roadmap: F1.2c-AC3
// The composition root hands the Gemini adapter the real user home, in which
// its configuration walk skips user-level entries (owner decision A).
func TestGeminiAdapterReceivesTheRealUserHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir reads it on Windows
	if got := newGeminiAdapter("/opt/gemini", "", sharedGitGuard).UserHome; got != home {
		t.Fatalf("UserHome = %q, want %q", got, home)
	}
}
