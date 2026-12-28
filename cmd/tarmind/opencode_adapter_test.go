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

// fakeOpenCodeHelp lists the flags OpenCode detection requires. ASSUMED(spike):
// the real `opencode run --help` text differs; detection checks flag names only.
const fakeOpenCodeHelp = "--format --model"

// openCodeFixture is a Git workspace, an Agent+Shell graph and a fake POSIX
// OpenCode CLI that edits actual.txt and reports a final JSON message.
func openCodeFixture(t *testing.T) (graphPath, binary string) {
	t.Helper()
	testenv.RequireDarwinOrLinux(t, "the OpenCode adapter")
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "base"}} {
		testenv.RequireExecutable(t, "/usr/bin/git")
		c := exec.Command("/usr/bin/git", args...)
		c.Dir = dir
		if b, e := c.CombinedOutput(); e != nil {
			t.Fatalf("%v %s", e, b)
		}
	}
	binary = filepath.Join(t.TempDir(), "opencode")
	script := "#!/bin/sh\ncase \"$*\" in\n *--version*) echo '1.0.150'; exit;;\n *--help*) echo '" + fakeOpenCodeHelp + "'; exit;;\nesac\ncat >/dev/null\nprintf edited >actual.txt\n" +
		`printf '%s\n' '{"type":"step_start","part":{}}'` + "\n" +
		`printf '%s\n' '{"type":"text","part":{"type":"text","text":"{\"summary\":\"done\",\"artifacts\":[]}"}}'` + "\n" +
		`printf '%s\n' '{"type":"step_finish","part":{"reason":"stop"}}'` + "\n"
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	graphPath = filepath.Join(t.TempDir(), "graph.yaml")
	graphText := "schema_version: 0\nid: opencode-test\ninputs: {}\nnodes:\n  agent:\n    type: agent\n    config:\n      adapter: opencode\n      workspace: " + dir + "\n      task: edit\n    outputs:\n      summary: {type: string, required: true}\n  shell:\n    type: shell\n    config:\n      command: /usr/bin/printf\n      args: [shell]\n    outputs:\n      stdout: {type: string}\nedges: []\noutputs: {}\n"
	if err := os.WriteFile(graphPath, []byte(graphText), 0o600); err != nil {
		t.Fatal(err)
	}
	return graphPath, binary
}

// roadmap: F1.2g-AC1
func TestCLIExplicitOpenCodeAdapterAgentAndShell(t *testing.T) {
	path, binary := openCodeFixture(t)
	var stdout, stderr bytes.Buffer
	code := runCommand(boundedContext(t), []string{"run", path, "--adapter", "opencode", "--opencode-bin", binary, "--opencode-model", "anthropic/test-model", "--json"}, &stdout, &stderr)
	if code != 0 || stderr.Len() != 0 || !strings.Contains(stdout.String(), `"type":"node_evidence"`) || !strings.Contains(stdout.String(), `"path":"actual.txt"`) || !strings.Contains(stdout.String(), `"adapter_id":"opencode"`) {
		t.Fatalf("code=%d stderr=%s stdout=%s", code, &stderr, &stdout)
	}
}

func TestOpenCodeAdapterRegistersNextToTheOthers(t *testing.T) {
	var choice adapterFlags
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	choice.register(fs, installedAdapters())
	args := []string{"--adapter", "codex", "--codex-bin", testenv.AbsPath("/opt/codex"), "--adapter", "gemini", "--gemini-bin", testenv.AbsPath("/opt/gemini"), "--adapter", "opencode", "--opencode-bin", testenv.AbsPath("/opt/opencode"), "--opencode-model", "openai/model-x"}
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	if err := choice.validate(); err != nil {
		t.Fatal(err)
	}
	adapters := choice.adapters()
	if len(adapters) != 3 || adapters["opencode"].ID() != "opencode" {
		t.Fatalf("adapters %v", adapters)
	}
}

// roadmap: F1.2g-AC8
// The model is required with the adapter, validated before any run and
// rejected without the adapter.
func TestCLIOpenCodeAdapterFlagValidation(t *testing.T) {
	for _, args := range [][]string{
		{"--adapter", "opencode"},
		{"--adapter", "opencode", "--opencode-bin", "/absolute"},
		{"--adapter", "opencode", "--opencode-bin", "relative", "--opencode-model", "a/b"},
		{"--adapter", "opencode", "--opencode-bin", "/absolute", "--opencode-model", ""},
		{"--adapter", "opencode", "--opencode-bin", "/absolute", "--opencode-model", "no-slash"},
		{"--adapter", "opencode", "--opencode-bin", "/absolute", "--opencode-model", "--share"},
		{"--adapter", "opencode", "--opencode-bin", "/absolute", "--opencode-model", "a/b c"},
		{"--opencode-bin", "/absolute"},
		{"--opencode-model", "a/b"},
		{"--adapter", "open-code", "--opencode-bin", "/absolute", "--opencode-model", "a/b"},
	} {
		var out, errout bytes.Buffer
		full := append([]string{"run", "unused"}, args...)
		full = append(full, "--json")
		if code := runCommand(context.Background(), full, &out, &errout); code != exitUsage {
			t.Errorf("args=%v code=%d %s", args, code, &out)
		}
	}
}

// roadmap: F1.2g-AC4
func TestCLIMissingOpenCodeBinaryIsNodeScopedAndNamesTheBinary(t *testing.T) {
	path, _ := openCodeFixture(t)
	var out, errout bytes.Buffer
	code := runCommand(boundedContext(t), []string{"run", path, "--adapter", "opencode", "--opencode-bin", filepath.Join(t.TempDir(), "missing"), "--opencode-model", "a/b", "--json"}, &out, &errout)
	if code != exitRun || !strings.Contains(out.String(), `"diagnostic_codes":["agent_unavailable"]`) || !strings.Contains(out.String(), "--opencode-bin is installed and runs") || strings.Contains(out.String(), `"type":"node_evidence"`) {
		t.Fatalf("code=%d %s %s", code, &out, &errout)
	}
}

// roadmap: F1.2g-AC4
func TestOpenCodeRemediesNameTheEntryPointFlags(t *testing.T) {
	if got := installedAdapters().cliRemedy("opencode"); !strings.Contains(got, "--adapter opencode --opencode-bin ABSOLUTE_PATH --opencode-model PROVIDER/MODEL") {
		t.Fatalf("run remedy = %q", got)
	}
	if got := installedAdapters().registeredRemedy("opencode"); strings.Contains(got, "--adapter") || !strings.Contains(got, "--opencode-bin") {
		t.Fatalf("registered remedy = %q", got)
	}
	if got := installedAdapters().serveRemedy("opencode"); !strings.Contains(got, "started without --opencode-bin; in the desktop, choose the OpenCode CLI in Settings, Agents") {
		t.Fatalf("serve remedy = %q", got)
	}
	if got := installedAdapters().cliRemedy("gemini"); strings.Contains(got, "model") {
		t.Fatalf("a row without an option gained one: %q", got)
	}
}

func TestServeRejectsARelativeOpenCodeBinBeforeAnnouncing(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runCommand(context.Background(), []string{"serve", "--store-dir", t.TempDir(), "--opencode-bin", "opencode"}, &out, &errOut)
	if code != exitUsage || out.Len() != 0 || !strings.Contains(errOut.String(), "--opencode-bin must be an absolute path") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
}

// --opencode-model needs --opencode-bin: a model without its binary is a usage error.
func TestServeOpenCodeModelWithoutBinIsAUsageError(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runCommand(context.Background(), []string{"serve", "--store-dir", t.TempDir(), "--opencode-model", "a/b"}, &out, &errOut)
	if code != exitUsage || out.Len() != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
}

func TestServeCapabilityOpenCodeBecomesAnAdapterRowWhenConfigured(t *testing.T) {
	r := capabilityDetector(adapterBins{opencodeAdapterID: filepath.Join(t.TempDir(), "opencode")}, installedAdapters()).Detect(context.Background())
	var rows []capability.Tool
	for _, tool := range r.Tools {
		if tool.ID == "opencode" {
			rows = append(rows, tool)
		}
	}
	posix := goruntime.GOOS == "linux" || goruntime.GOOS == "darwin"
	want := map[bool]capability.Status{true: capability.StatusMissing, false: capability.StatusUnsupportedPlatform}[posix]
	if len(rows) != 1 || rows[0].Kind != "agent_adapter" || rows[0].Status != want {
		t.Fatalf("opencode rows %+v", rows)
	}
}

// roadmap: F1.2g-AC3
// The composition root hands the OpenCode adapter the real user home, in which
// its configuration walk skips user-level entries (owner decision A).
func TestOpenCodeAdapterReceivesTheRealUserHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir reads it on Windows
	if got := newOpenCodeAdapter("/opt/opencode", "a/b", "", sharedGitGuard).UserHome; got != home {
		t.Fatalf("UserHome = %q, want %q", got, home)
	}
}
