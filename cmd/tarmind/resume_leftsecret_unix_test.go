//go:build linux || darwin

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/store"
)

const leftKey = "tk-left-by-the-killed-node"

// cutShellRun is a resumable run of one Shell node with a secret, killed after
// the node wrote its secret into the file left. Its first command line writes
// the file and waits; any later one only leaves the marker again.
type cutShellRun struct {
	store            store.Store
	id, left, marker string
}

func newCutShellRun(t *testing.T, mode, left string) cutShellRun {
	t.Helper()
	h := newHold(t)
	t.Setenv("TARMIND_TEST_LOGIN", leftKey)
	workspace := canonicalDir(t)
	isolationGit(t, workspace, "init", "-q")
	writeTestFile(t, filepath.Join(workspace, ".gitignore"), ".env\n")
	writeTestFile(t, filepath.Join(workspace, "tracked.txt"), "base\n")
	isolationGit(t, workspace, "add", ".gitignore", "tracked.txt")
	isolationGit(t, workspace, "commit", "-qm", "base")
	markers := t.TempDir()
	run := cutShellRun{store: store.Store{Dir: t.TempDir()}, left: filepath.Join(workspace, left), marker: filepath.Join(markers, "again")}
	script := "if [ -e " + strconv.Quote(filepath.Join(markers, "first")) + " ]; then : >" + strconv.Quote(run.marker) + "; exit 0; fi; : >" +
		strconv.Quote(filepath.Join(markers, "first")) + `; printf 'token=%s\n' "$TOKEN" >` + strconv.Quote(left) + "; " + h.script()
	graph := filepath.Join(t.TempDir(), "graph.yaml")
	writeTestFile(t, graph, "schema_version: 0\nid: left-secret\ninputs: {}\nsecrets:\n  login: {secret_ref: env/TARMIND_TEST_LOGIN}\n"+
		"policy: {mode: "+mode+", defaults: {network: on}}\nnodes:\n  write:\n    type: shell\n    config: {command: /bin/sh, args: [-c, "+
		strconv.Quote(script)+"], cwd: "+strconv.Quote(workspace)+", secret_env: {TOKEN: login}}\nedges: []\noutputs: {}\n")
	runner := startCrashChild(t, "TestCrashHelperProcess", "cli", false, "run", graph, "--store-dir", run.store.Dir, "--resumable")
	pid := h.await(t, nil)
	run.id = onlyRunID(t, run.store.Dir)
	awaitRunning(t, run.store.Dir, run.id, pid)
	runner.kill()
	if code, out, errOut := cli(t, "runs", "orphans", run.id, "--terminate", "--store-dir", run.store.Dir); code != exitOK {
		t.Fatalf("code=%d %s %s", code, out, errOut)
	}
	return run
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// ranAgain reports that the retried command was started.
func (r cutShellRun) ranAgain(t *testing.T) bool {
	t.Helper()
	_, err := os.Stat(r.marker)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return err == nil
}

func (r cutShellRun) requireNoValue(t *testing.T, texts ...string) {
	t.Helper()
	surfaces := storeSurfaces(t, r.store.Dir)
	surfaces["output"] = strings.Join(texts, "\n")
	requireNoForm(t, surfaces, leftKey)
}

// The ignored file, the untracked one and the changed tracked one are searched.
//
// roadmap: F3.8-AC11
func TestRunsResumeBlocksANodeThatWroteItsSecretBeforeItWasKilled(t *testing.T) {
	for name, left := range map[string]string{"ignored": ".env", "untracked": "notes.txt", "tracked": "tracked.txt"} {
		t.Run(name, func(t *testing.T) {
			run := newCutShellRun(t, "enforce", left)
			exit, out, errOut := resumeCLI(t, run.store, run.id, "--retry", "write", "--json")
			if exit == exitOK || !strings.Contains(out, "policy_blocked") || run.ranAgain(t) {
				t.Fatalf("exit=%d ran=%t %s %s", exit, run.ranAgain(t), out, errOut)
			}
			log := logBytes(t, run.store, run.id)
			for _, want := range []string{`"reason":"secret_in_workspace"`, `"outcome":"blocked"`, `"path":"` + left + `"`, `"secret_name":"login"`} {
				if !strings.Contains(log, want) {
					t.Fatalf("the log has no %s: %s", want, log)
				}
			}
			run.requireNoValue(t, out, errOut)
		})
	}
}

// roadmap: F3.8-AC11
func TestRunsResumeInAuditModeRecordsTheLeftSecretAndRunsTheNode(t *testing.T) {
	run := newCutShellRun(t, "audit", ".env")
	exit, out, errOut := resumeCLI(t, run.store, run.id, "--retry", "write", "--json")
	log := logBytes(t, run.store, run.id)
	if exit != exitOK || !run.ranAgain(t) || !strings.Contains(log, `"outcome":"recorded"`) || !strings.Contains(log, `"path":".env"`) {
		t.Fatalf("exit=%d %s %s %s", exit, out, errOut, log)
	}
	run.requireNoValue(t, out, errOut)
}

// roadmap: F3.8-AC11
func TestRunsResumeRunsANodeWhoseLeftFileNoLongerHoldsTheSecret(t *testing.T) {
	run := newCutShellRun(t, "enforce", ".env")
	writeTestFile(t, run.left, "token=\n")
	exit, out, errOut := resumeCLI(t, run.store, run.id, "--retry", "write", "--json")
	if exit != exitOK || !run.ranAgain(t) || !strings.Contains(out, "secrets_not_compared") {
		t.Fatalf("exit=%d %s %s", exit, out, errOut)
	}
}
