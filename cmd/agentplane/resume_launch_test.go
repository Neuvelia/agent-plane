package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agentplane/internal/domain/events"
	"agentplane/internal/domain/resume"
	"agentplane/internal/store"
	"agentplane/internal/testenv"
)

// What `runs resume` restores from the manifest and what it refuses to carry
// over (F3.3 FR3, FR4).

// A used-up run limit, restored from the manifest, only finishes the run: no
// node starts, no value or workspace is read and the flags have no effect (FR3).
func TestRunsResumeThatOnlyFinishesSaysSo(t *testing.T) {
	s, work, id := cutRun(t)
	removeValue(t, s, work, id)
	editManifest(t, s, id, func(m map[string]any) {
		m["run_timeout_ns"], m["workspace_path"] = 1, filepath.Join(work, "gone")
	})
	code, document, errout := resumeJSON(t, s, id, "--retry", "b")
	want := []resume.WarningCode{resume.WarnNoRecord, warnFinishOnly, warnNoEffect}
	if code != exitRunTimeout || document.Status != "cancelled" || !slices.Equal(warningNames(document), want) {
		t.Fatalf("code=%d %+v %s", code, document, errout)
	}
	if !strings.Contains(errout, "no node is started") || !strings.Contains(errout, "have no effect") {
		t.Fatalf("stderr %q", errout)
	}
	if got := counts(t, work); got["b"] != 1 || got["d"] != 1 {
		t.Fatalf("executions = %v", got)
	}
}

func TestUntouchedIntegrationRefIsReported(t *testing.T) {
	for _, c := range []struct {
		ref  resume.UntouchedIntegration
		want string
	}{
		{resume.UntouchedIntegration{}, "could not be read"},
		{resume.UntouchedIntegration{Observed: true, KeptTip: "abc"}, "does not exist, the kept work is abc"},
		{resume.UntouchedIntegration{Observed: true, Tip: "def"}, "points to def"},
	} {
		got := resumeWarnings(resume.Plan{Untouched: &c.ref}, resume.Selection{})
		if len(got) != 1 || got[0].Code != warnRefUntouched || !strings.Contains(got[0].Text, c.want) {
			t.Fatalf("%+v: %+v", c.ref, got)
		}
	}
}

func TestResumeUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"runs", "resume"}, {"runs", "resume", "--json"}, {"runs", "resume", "id", "extra"},
		{"runs", "resume", "id", "--json", "--watch"}, {"runs", "resume", "id", "--unknown"},
	} {
		if code, out, errout := cli(t, args...); code != exitUsage || out+errout == "" {
			t.Fatalf("%v: code=%d %q %q", args, code, out, errout)
		}
	}
}

// ADR-0083 decision 8: the command is not offered on Windows. Nothing of the
// store is touched, so a store that does not exist is not looked at.
func TestRunsResumeIsNotOfferedOnWindows(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "absent")
	for _, extra := range [][]string{nil, {"--json"}} {
		var out, errout bytes.Buffer
		args := append([]string{"00000000-0000-4000-8000-000000000000", "--store-dir", dir}, extra...)
		code := resumeCommand(context.Background(), windowsGOOS, args, &out, &errout)
		text := out.String() + errout.String()
		if code != exitRun || !strings.Contains(text, "not offered on Windows") || strings.Contains(text, "E_RESUME") {
			t.Fatalf("code=%d %q", code, text)
		}
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatalf("the store was touched: %v", err)
	}
}

// Relative paths of the graph start from the directory of the original run, and
// a relative --store-dir from that of the caller.
func TestRunsResumeFromAnotherDirectory(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	parent := t.TempDir()
	workspace := filepath.Join(parent, "workspace")
	// The workspace is a link: only PWD keeps its name, which the run recorded.
	if err := os.Mkdir(workspace+"-real", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(workspace+"-real", workspace); err != nil {
		t.Fatal(err)
	}
	path := graphFile(t, `schema_version: 0
id: relative
inputs: {}
nodes:
  w:
    type: shell
    config: {command: /bin/sh, args: [-c, "echo ran >> marks; pwd; /usr/bin/printenv PWD"], env_allowlist: [PWD]}
    outputs: {stdout: {type: string}}
edges: []
outputs: {where: {from: w.outputs.stdout}}
`)
	changeDir(t, workspace)
	if code, _, errout := cli(t, "run", path, "--store-dir", filepath.Join(parent, "store"), "--resumable"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	s := store.Store{Dir: filepath.Join(parent, "store")}
	id, _ := onlyRun(t, s.Dir)
	cutLog(t, s, id, events.NodeStarted, "w")
	changeDir(t, parent)
	code, out, errout := cli(t, "runs", "resume", id, "--store-dir", "store", "--retry", "w", "--json")
	var document resumeDocument
	if err := json.Unmarshal([]byte(out), &document); err != nil || code != exitOK {
		t.Fatalf("code=%d %s %s", code, out, errout)
	}
	if text, _ := document.Outputs[0].Value.(string); text != workspace+"\n"+workspace+"\n" {
		t.Fatalf("ran in %q", text)
	}
	marks, err := os.ReadFile(filepath.Join(workspace, "marks"))
	if err != nil || strings.Count(string(marks), "ran") != 2 {
		t.Fatalf("%q %v", marks, err)
	}
	if now, err := os.Getwd(); err != nil || now != parent {
		t.Fatalf("the command left the process in %q %v", now, err)
	}
}

// changeDir is t.Chdir, which Go 1.23 does not have.
func changeDir(t *testing.T, dir string) {
	t.Helper()
	before, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PWD", dir)
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(before) })
}

func TestResumeRevalidatesAdapterBinary(t *testing.T) {
	s, _, id := cutRun(t)
	for _, c := range []struct {
		adapter map[string]any
		message string
	}{
		{map[string]any{"id": "codex", "binary": "relative/codex"}, "ABSOLUTE_PATH"},
		{map[string]any{"id": "nope", "binary": "/bin/sh"}, "--adapter must be"},
		{map[string]any{"id": "codex", "binary": "/bin/sh", "option": "m"}, "has no option"},
		{map[string]any{"id": "opencode", "binary": "/bin/sh"}, "--opencode-model"},
	} {
		editManifest(t, s, id, func(m map[string]any) { m["adapters"] = []any{c.adapter} })
		requireCommandRefused(t, s, id, refusalCase{args: retryB, exit: exitRun, message: c.message})
	}
}

// A recorded binary that is gone is refused before anything is appended.
func TestResumeRefusesAMissingAdapterBinary(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the Codex adapter")
	s, binary, id := agentRun(t)
	cutLog(t, s, id, events.NodeStarted, "agent")
	if err := os.Remove(binary); err != nil {
		t.Fatal(err)
	}
	requireCommandRefused(t, s, id, refusalCase{args: []string{"--retry", "agent"}, exit: exitRun, message: "adapter codex is not usable"})
}

// agentRun is a finished resumable run of one Agent node on a fake Codex CLI.
func agentRun(t *testing.T) (store.Store, string, string) {
	t.Helper()
	testenv.RequireExecutable(t, "/usr/bin/git")
	workspace, dir := t.TempDir(), t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "base"}} {
		command := exec.Command("/usr/bin/git", args...)
		command.Dir = workspace
		if out, err := command.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	binary := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(binary, []byte(fakeCodex), 0o700); err != nil {
		t.Fatal(err)
	}
	path := graphFile(t, "schema_version: 0\nid: resumed-agent\ninputs: {}\nnodes:\n  agent:\n    type: agent\n    config: {adapter: codex, workspace: "+workspace+", task: edit}\n    outputs: {summary: {type: string, required: true}}\nedges: []\noutputs: {}\n")
	if code, _, errout := cli(t, "run", path, "--store-dir", dir, "--resumable", "--adapter", "codex", "--codex-bin", binary); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	id, _ := onlyRun(t, dir)
	return store.Store{Dir: dir}, binary, id
}

const fakeCodex = `#!/bin/sh
case "$*" in
 *--version*) echo 'codex-cli 0.163.0-alpha.10.2';exit;;
 *--help*) echo '--no-daemon --ask-for-approval --sandbox --ignore-user-config --ephemeral --json --color --cd --output-schema --output-last-message';exit;;
esac
while [ $# -gt 0 ];do case "$1" in --output-last-message) shift;result=$1;; esac;shift;done
cat >/dev/null
printf '{"summary":"done","artifacts":[]}' >"$result"
`

// humanRun is a finished resumable run of w, then a human node.
func humanRun(t *testing.T) (store.Store, string) {
	t.Helper()
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	path := graphFile(t, `schema_version: 0
id: resumed-human
inputs: {}
nodes:
  w:
    type: shell
    config: {command: /bin/sh, args: [-c, "printf w"]}
    outputs: {stdout: {type: string}}
  ask:
    type: human
    inputs: {in: {type: string, required: true}}
    config: {prompt: ok}
    outputs: {decision: {type: string}}
edges: [{from: w.outputs.stdout, to: ask.inputs.in}]
outputs: {}
`)
	dir := t.TempDir()
	if code, _, errout := cli(t, "run", path, "--store-dir", dir, "--resumable", "--approve", "ask"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	id, _ := onlyRun(t, dir)
	return store.Store{Dir: dir}, id
}

// What the runtime cannot resume yet (T5) is refused without an E_RESUME code.
func TestRunsResumeRefusesWaitingAndDecidedHumanNodes(t *testing.T) {
	s, id := humanRun(t)
	cutLog(t, s, id, events.ApprovalRequested, "ask")
	requireCommandRefused(t, s, id, refusalCase{exit: exitRun, message: "waiting human nodes is not supported yet: ask"})
	cutLog(t, s, id, events.NodeFinished, "w")
	requireCommandRefused(t, s, id, refusalCase{args: []string{"--approve", "ask"}, exit: exitRun, message: "decisions given in advance is not supported yet: ask"})
}

func TestRunsResumeRefusesIsolatedNodes(t *testing.T) {
	f := newShellIsolationFixture(t)
	node := shellIsolationNode("iso", "", "echo made > made.txt")
	path := graphFile(t, "schema_version: 0\nid: isolated-resume\nunits: [iso]\ninputs: {}\nnodes:\n"+strings.ReplaceAll(node, "GATE_CWD", quote(f.source))+"edges: []\noutputs: {}\n")
	dir := t.TempDir()
	changeDir(t, f.source)
	if code, _, errout := cli(t, "run", path, "--store-dir", dir, "--resumable", "--worktree-root", f.root); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	s := store.Store{Dir: dir}
	id, _ := onlyRun(t, dir)
	cutLog(t, s, id, events.NodeStarted, "iso")
	requireCommandRefused(t, s, id, refusalCase{args: []string{"--retry", "iso"}, exit: exitRun, message: "isolation: worktree nodes is not supported yet: iso"})
}

// The policy mode of the first process is restored, not the default.
func TestRunsResumeRestoresThePolicyMode(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	path := graphFile(t, `schema_version: 0
id: resumed-policy
inputs: {}
nodes:
  w:
    type: shell
    config: {command: /bin/sh, args: [-c, "true"], policy: {network: on}}
edges: []
outputs: {}
`)
	dir := t.TempDir()
	if code, _, errout := cli(t, "run", path, "--store-dir", dir, "--resumable", "--policy-mode", "enforce"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	s := store.Store{Dir: dir}
	id, _ := onlyRun(t, dir)
	cutLog(t, s, id, events.NodeStarted, "w")
	if code, _, errout := resumeCLI(t, s, id, "--retry", "w"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	record, err := s.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	resumedAt := slices.IndexFunc(record.Events, func(e events.Event) bool { return e.Type == events.RunResumed })
	var modes []string
	for _, e := range record.Events[resumedAt:] {
		if p, ok := e.Payload.(events.PolicyEvaluatedPayload); ok {
			modes = append(modes, p.Mode)
		}
	}
	if !slices.Equal(modes, []string{events.PolicyModeEnforce}) {
		t.Fatalf("modes after run_resumed: %v", modes)
	}
}

// A resumed node gets the redaction of the first process from the current
// environment: no output of the command and no line of the log holds it.
func TestRunsResumeShowsNoSecretValue(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /usr/bin/printf")
	const secret = "resume-secret-5be2"
	t.Setenv("AP_RESUME_SECRET", secret)
	dir := t.TempDir()
	path := graphFile(t, `schema_version: 0
id: resumed-secret
inputs: {}
nodes:
  w:
    type: shell
    config: {command: /bin/sh, args: [-c, "printf %s \"$AP_RESUME_SECRET\""], env_allowlist: [AP_RESUME_SECRET]}
    outputs: {stdout: {type: string}}
edges: []
outputs: {out: {from: w.outputs.stdout}}
`)
	code, out, errout := cli(t, "run", path, "--store-dir", dir, "--resumable", "--redact-env", "AP_RESUME_SECRET", "--record-values", "--keep-shell-logs")
	if code != exitOK {
		t.Fatalf("code=%d %s %s", code, out, errout)
	}
	s := store.Store{Dir: dir}
	id, _ := onlyRun(t, dir)
	for _, mode := range [][]string{{"--json"}, {"--watch"}, nil} {
		cutLog(t, s, id, events.NodeStarted, "w")
		code, out, errout = resumeCLI(t, s, id, append([]string{"--retry", "w"}, mode...)...)
		if code != exitOK || strings.Contains(out+errout+logBytes(t, s, id), secret) || !strings.Contains(out+errout, "***") {
			t.Fatalf("%v: code=%d %q %q", mode, code, out, errout)
		}
	}
}
