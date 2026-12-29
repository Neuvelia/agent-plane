//go:build linux || darwin

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// F3.3-Q14 and Q15 through the command.

// scopeViolatingCodex writes inside src/ every time and, on its first run only,
// the file @STRAY@ outside it.
const scopeViolatingCodex = `#!/bin/sh
case "$*" in
 *--version*) echo 'codex-cli 0.163.0-alpha.10.2';exit;;
 *--help*) echo '--no-daemon --ask-for-approval --sandbox --ignore-user-config --ephemeral --json --color --cd --output-schema --output-last-message';exit;;
esac
while [ $# -gt 0 ];do case "$1" in --cd) shift;work=$1;; --output-last-message) shift;result=$1;; esac;shift;done
cd "$work" || exit 1
cat >/dev/null
mkdir -p src
printf allowed >src/a.go
[ -e "$0.ran" ] || printf forbidden >'@STRAY@'
: >"$0.ran"
printf '{"summary":"candidate","artifacts":[]}' >"$result"
`

// scopeCrash is a resumable run of one Agent node limited to src/, cut after its
// red changed_files_scope check.
func scopeCrash(t *testing.T, stray string, extra ...string) (store.Store, string, string) {
	t.Helper()
	return scopeCrashOver(t, stray, func(string) {}, extra...)
}

// scopeCrashOver is scopeCrash over a repository that prepare has added to.
func scopeCrashOver(t *testing.T, stray string, prepare func(workspace string), extra ...string) (store.Store, string, string) {
	t.Helper()
	testenv.RequireDarwinOrLinux(t, "the Codex adapter")
	workspace, dir := t.TempDir(), t.TempDir()
	isolationGit(t, workspace, "init", "-q")
	isolationGit(t, workspace, "commit", "--allow-empty", "-qm", "base")
	prepare(workspace)
	binary := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(binary, []byte(strings.ReplaceAll(scopeViolatingCodex, "@STRAY@", stray)), 0o700); err != nil {
		t.Fatal(err)
	}
	path := graphFile(t, fmt.Sprintf(`schema_version: 0
id: resumed-scope
units: [work]
inputs: {}
nodes:
  work:
    type: agent
    config: {adapter: codex, workspace: %[1]q, task: edit, allowed_paths: ["src/**"]}
    outputs: {summary: {type: string, required: true}}
    loop:
      max_attempts: 1
      gate:
        inputs: {candidate: {type: string, required: true}}
        config: {check_id: scope, kind: changed_files_scope, input: candidate, mode: deny, workspace: %[1]q, allowed_paths: ["src/**"]}
      bindings:
        - {from: candidate.outputs.summary, to: gate.inputs.candidate}
edges: []
outputs: {}
`, workspace))
	args := append([]string{"run", path, "--store-dir", dir, "--resumable", "--adapter", "codex", "--codex-bin", binary}, extra...)
	if code, _, errout := cli(t, args...); code != exitRun {
		t.Fatalf("code=%d %s", code, errout)
	}
	s := store.Store{Dir: dir}
	id, _ := onlyRun(t, dir)
	cutLog(t, s, id, events.GateCheck, "work")
	return s, workspace, id
}

func TestRunsResumeRefusesARetryThatWouldHideAStrayFile(t *testing.T) {
	s, workspace, id := scopeCrash(t, "outside.go")
	args := append([]string{"--retry", "work"}, recordedFlags(t, s, id)...)
	requireCommandRefused(t, s, id, refusalCase{args: args, exit: exitRun, code: resume.CodeScopeViolation, message: `"outside.go"`})
	_, document, _ := resumeJSON(t, s, id, args...)
	if want := []cliPath{{NodeID: "work", Path: "outside.go"}}; !slices.Equal(document.Error.Paths, want) {
		t.Fatalf("paths = %+v", document.Error.Paths)
	}
	// Git cannot be asked: the reason is reported, not taken for a clean workspace.
	moved := filepath.Join(t.TempDir(), "git")
	if err := os.Rename(filepath.Join(workspace, ".git"), moved); err != nil {
		t.Fatal(err)
	}
	requireCommandRefused(t, s, id, refusalCase{args: args, exit: exitRun, message: "cannot be checked"})
	if err := os.Rename(moved, filepath.Join(workspace, ".git")); err != nil {
		t.Fatal(err)
	}
	// Staged as well as written: deleting the file alone is not enough.
	isolationGit(t, workspace, "add", "outside.go")
	if err := os.Remove(filepath.Join(workspace, "outside.go")); err != nil {
		t.Fatal(err)
	}
	requireCommandRefused(t, s, id, refusalCase{args: args, exit: exitRun, code: resume.CodeScopeViolation, message: "rm --cached"})
	isolationGit(t, workspace, "rm", "--cached", "--ignore-unmatch", "--", "outside.go")
	code, document, errout := resumeJSON(t, s, id, args...)
	if code != exitOK || document.Status != "succeeded" || !slices.Contains(warningNames(document), resume.WarnLeftoversRestored) {
		t.Fatalf("code=%d %+v %s", code, document, errout)
	}
}

func TestRunsResumeMasksARedactedValueInAFileName(t *testing.T) {
	const secret = "stray-secret-91fc"
	t.Setenv("AP_STRAY_SECRET", secret)
	s, _, id := scopeCrash(t, "leak-"+secret+".go", "--redact-env", "AP_STRAY_SECRET")
	requireCommandRefused(t, s, id, refusalCase{args: []string{"--retry", "work"}, exit: exitRun, code: resume.CodeScopeViolation, message: `"leak-***.go"`})
	for _, mode := range [][]string{{"--json"}, nil} {
		_, out, errout := resumeCLI(t, s, id, append(append([]string{"--retry", "work"}, recordedFlags(t, s, id)...), mode...)...)
		if strings.Contains(out+errout+logBytes(t, s, id), secret) {
			t.Fatalf("%v shows the value: %q %q", mode, out, errout)
		}
	}
}

// The warning after a clean-up names the recorded files and what HEAD still
// holds; a value in such a name is masked there too.
func TestRunsResumeMasksARedactedValueInAWarning(t *testing.T) {
	const secret = "warned-secret-4aa7"
	t.Setenv("AP_STRAY_SECRET", secret)
	stray := "leak-" + secret + ".go"
	seed := func(workspace string) {
		if err := os.WriteFile(filepath.Join(workspace, stray), []byte("original"), 0o600); err != nil {
			t.Fatal(err)
		}
		isolationGit(t, workspace, "add", stray)
		isolationGit(t, workspace, "commit", "-qm", "seed")
	}
	for _, mode := range [][]string{{"--json"}, nil} {
		s, workspace, id := scopeCrashOver(t, stray, seed, "--redact-env", "AP_STRAY_SECRET")
		// A commit keeps the change, so the warning quotes the name Git reports.
		baseline := strings.TrimSpace(isolationGit(t, workspace, "rev-parse", "HEAD"))
		isolationGit(t, workspace, "commit", "-qm", "stray", "--", stray)
		isolationGit(t, workspace, "restore", "--source="+baseline, "--staged", "--worktree", "--", stray)
		code, out, errout := resumeCLI(t, s, id, append(append([]string{"--retry", "work"}, recordedFlags(t, s, id)...), mode...)...)
		all := out + errout
		if code != exitOK || strings.Contains(all+logBytes(t, s, id), secret) || !strings.Contains(all, "leak-***.go") ||
			!strings.Contains(errout, "warning: leftovers_restored: ") || !strings.Contains(errout, "a commit holds that change") {
			t.Fatalf("%v: code=%d %q %q", mode, code, out, errout)
		}
	}
}

func TestRunsResumeWarnsThatSecretsAreNotCompared(t *testing.T) {
	t.Setenv("AP_WARN_SECRET", "warn-secret-77aa")
	s, id := secretRun(t, "--redact-env", "AP_WARN_SECRET")
	cutLog(t, s, id, events.NodeStarted, "w")
	code, document, errout := resumeJSON(t, s, id, "--retry", "w")
	if code != exitOK || !slices.Contains(warningNames(document), resume.WarnSecretsNotCompared) || !strings.Contains(errout, "warning: secrets_not_compared: ") {
		t.Fatalf("code=%d %+v %s", code, document, errout)
	}
}

func TestRunsResumeOfARunStartedByServe(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	work := t.TempDir()
	isolationGit(t, work, "init", "-q")
	isolationGit(t, work, "commit", "--allow-empty", "-qm", "base")
	served := startServe(t, "--resumable")
	served.register(t, work)
	path := filepath.Join(work, "graph.yaml")
	doc := "schema_version: 0\nid: served-resume\ninputs: {}\nnodes:\n  w:\n    type: shell\n    config: {command: /bin/sh, args: [-c, \"printf served\"]}\n    outputs: {stdout: {type: string}}\nedges: []\noutputs: {out: {from: w.outputs.stdout}}\n"
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	id := postRun(t, served, path)
	awaitServedEnd(t, served, id)
	s := store.Store{Dir: served.dir}
	cutLog(t, s, id, events.NodeStarted, "w")
	code, out, errout := resumeCLI(t, s, id, "--retry", "w", "--json")
	var document resumeDocument
	if err := json.Unmarshal([]byte(out), &document); err != nil || code != exitOK || document.Status != "succeeded" || document.Outputs[0].Value != "served" {
		t.Fatalf("code=%d %s %s", code, out, errout)
	}
}

// sharedCodex writes shared/@NAME@ for the task "base". For the other task it
// writes src/a.go and, on its first run only, overwrites the file of "base".
const sharedCodex = `#!/bin/sh
case "$*" in
 *--version*) echo 'codex-cli 0.163.0-alpha.10.2';exit;;
 *--help*) echo '--no-daemon --ask-for-approval --sandbox --ignore-user-config --ephemeral --json --color --cd --output-schema --output-last-message';exit;;
esac
while [ $# -gt 0 ];do case "$1" in --cd) shift;work=$1;; --output-last-message) shift;result=$1;; esac;shift;done
cd "$work" || exit 1
mkdir -p src shared
if grep -q TASK-BASE; then
 printf accepted >'shared/@NAME@'
else
 printf allowed >src/a.go
 [ -e "$0.ran" ] || printf forbidden >'shared/@NAME@'
 : >"$0.ran"
fi
printf '{"summary":"candidate","artifacts":[]}' >"$result"
`

// sharedCrash is a resumable run of the accepted node base and then of work in
// one workspace, cut after the red scope check of work.
func sharedCrash(t *testing.T, name string, extra ...string) (store.Store, string) {
	t.Helper()
	testenv.RequireDarwinOrLinux(t, "the Codex adapter")
	workspace, dir := t.TempDir(), t.TempDir()
	isolationGit(t, workspace, "init", "-q")
	isolationGit(t, workspace, "commit", "--allow-empty", "-qm", "base")
	binary := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(binary, []byte(strings.ReplaceAll(sharedCodex, "@NAME@", name)), 0o700); err != nil {
		t.Fatal(err)
	}
	node := func(id, task, allowed, inputs string) string {
		return fmt.Sprintf(`  %[1]s:
    type: agent
    config: {adapter: codex, workspace: %[2]q, task: %[3]s, allowed_paths: [%[4]q]}
%[5]s    outputs: {summary: {type: string, required: true}}
    loop:
      max_attempts: 1
      gate:
        inputs: {candidate: {type: string, required: true}}
        config: {check_id: scope, kind: changed_files_scope, input: candidate, mode: deny, workspace: %[2]q, allowed_paths: [%[4]q]}
      bindings:
        - {from: candidate.outputs.summary, to: gate.inputs.candidate}
`, id, workspace, task, allowed, inputs)
	}
	path := graphFile(t, "schema_version: 0\nid: shared-scope\nunits: [base, work]\ninputs: {}\nnodes:\n"+
		node("base", "TASK-BASE", "shared/**", "")+node("work", "edit", "src/**", "    inputs: {in: {type: string, required: true}}\n")+
		"edges: [{from: base.outputs.summary, to: work.inputs.in}]\noutputs: {}\n")
	args := append([]string{"run", path, "--store-dir", dir, "--resumable", "--adapter", "codex", "--codex-bin", binary}, extra...)
	if code, _, errout := cli(t, args...); code != exitRun {
		t.Fatalf("code=%d %s", code, errout)
	}
	s := store.Store{Dir: dir}
	id, _ := onlyRun(t, dir)
	cutLog(t, s, id, events.GateCheck, "work")
	return s, id
}

// A path that holds the accepted work of another node is refused with that node
// named and without a command that would destroy the work.
func TestRunsResumeNamesTheAcceptedNodeOfAPath(t *testing.T) {
	// The value is set to a part of the file name only after the run: a name
	// that was redacted in the log is not a recorded one.
	const secret = "shared-secret-5d20"
	t.Setenv("AP_SHARED_SECRET", "the-value-of-the-first-process")
	s, id := sharedCrash(t, "held-"+secret+".go", "--redact-env", "AP_SHARED_SECRET")
	t.Setenv("AP_SHARED_SECRET", secret)
	args := append([]string{"--retry", "work"}, recordedFlags(t, s, id)...)
	code, out, errout := resumeCLI(t, s, id, args...)
	jsonCode, document, jsonErrout := resumeJSON(t, s, id, args...)
	if code != exitRun || jsonCode != exitRun || document.Error == nil || document.Error.Code != resume.CodeScopeViolation {
		t.Fatalf("code=%d,%d %q %+v", code, jsonCode, errout, document.Error)
	}
	want := []cliPath{{NodeID: "work", Path: "shared/held-***.go", AcceptedBy: "base"}}
	if !slices.Equal(document.Error.Paths, want) {
		t.Fatalf("paths = %+v", document.Error.Paths)
	}
	for _, text := range []string{errout, document.Error.Message} {
		if !strings.Contains(text, `"shared/held-***.go"`) || !strings.Contains(text, "may hold accepted work of node base") ||
			strings.Contains(text, "git --literal-pathspecs") {
			t.Fatalf("%q", text)
		}
	}
	if strings.Contains(out+errout+jsonErrout+fmt.Sprintf("%+v%s", document, document.Error.Message), secret) {
		t.Fatalf("a mode shows the value: %q %q %+v", out, errout, document)
	}
}
