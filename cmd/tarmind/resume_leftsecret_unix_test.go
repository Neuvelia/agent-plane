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

// cut is how one killed run is set up: the value is written to left, then is
// the shell that runs after it, and graphInside puts the graph file in the
// repository the node works in, graphForeign in one of its own.
type cut struct {
	mode, left, then          string
	graphInside, graphForeign bool
}

func newCutShellRun(t *testing.T, how cut) cutShellRun {
	t.Helper()
	h := newHold(t)
	t.Setenv("TARMIND_TEST_LOGIN", leftKey)
	workspace := canonicalDir(t)
	isolationGit(t, workspace, "init", "-q")
	writeTestFile(t, filepath.Join(workspace, ".gitignore"), ".env\nig/\n")
	writeTestFile(t, filepath.Join(workspace, "tracked.txt"), "base\n")
	graph := filepath.Join(t.TempDir(), "graph.yaml")
	if how.graphInside {
		graph = filepath.Join(workspace, "graph.yaml")
	}
	isolationGit(t, workspace, "add", ".gitignore", "tracked.txt")
	isolationGit(t, workspace, "commit", "-qm", "base")
	if how.graphForeign {
		commitElsewhere(t, filepath.Dir(graph))
	}
	markers := t.TempDir()
	left := how.left
	run := cutShellRun{store: store.Store{Dir: t.TempDir()}, left: filepath.Join(workspace, left), marker: filepath.Join(markers, "again")}
	script := "if [ -e " + strconv.Quote(filepath.Join(markers, "first")) + " ]; then : >" + strconv.Quote(run.marker) + "; exit 0; fi; : >" +
		strconv.Quote(filepath.Join(markers, "first")) + "; /bin/mkdir -p " + strconv.Quote(filepath.Dir(left)) +
		`; printf 'token=%s\n' "$TOKEN" >` + strconv.Quote(left) + "; " + how.then + h.script()
	writeTestFile(t, graph, "schema_version: 0\nid: left-secret\ninputs: {}\nsecrets:\n  login: {secret_ref: env/TARMIND_TEST_LOGIN}\n"+
		"policy: {mode: "+how.mode+", defaults: {network: on}}\nnodes:\n  write:\n    type: shell\n    config: {command: /bin/sh, args: [-c, "+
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

// commitElsewhere makes dir a repository of its own with a commit the
// workspace does not have.
func commitElsewhere(t *testing.T, dir string) {
	t.Helper()
	isolationGit(t, dir, "init", "-q")
	writeTestFile(t, filepath.Join(dir, "other.txt"), "other\n")
	isolationGit(t, dir, "add", "other.txt")
	isolationGit(t, dir, "commit", "-qm", "other")
}

// resume retries the node and returns the exit code, the output and the log.
func (r cutShellRun) resume(t *testing.T) (int, string, string) {
	t.Helper()
	exit, out, errOut := resumeCLI(t, r.store, r.id, "--retry", "write", "--json")
	log := logBytes(t, r.store, r.id)
	r.requireNoValue(t, out, errOut)
	return exit, out + errOut, log
}

func requireAll(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Fatalf("no %s in: %s", want, text)
		}
	}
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
			run := newCutShellRun(t, cut{mode: "enforce", left: left})
			exit, out, log := run.resume(t)
			if exit == exitOK || run.ranAgain(t) {
				t.Fatalf("exit=%d ran=%t %s", exit, run.ranAgain(t), out)
			}
			requireAll(t, out, "policy_blocked")
			requireAll(t, log, `"reason":"secret_in_workspace"`, `"outcome":"blocked"`, `"path":"`+left+`"`, `"secret_name":"login"`)
		})
	}
}

const commitLeft = "/usr/bin/git add new.txt; /usr/bin/git -c user.name=n -c user.email=n@example.invalid commit -qm left; "

// The run recorded the commit it started from in the repository of its graph,
// so a file the node committed is compared with that commit.
//
// roadmap: F3.8-AC11
func TestRunsResumeBlocksANodeThatCommittedItsSecretBeforeItWasKilled(t *testing.T) {
	run := newCutShellRun(t, cut{mode: "enforce", left: "new.txt", then: commitLeft, graphInside: true})
	exit, out, log := run.resume(t)
	if exit == exitOK || run.ranAgain(t) {
		t.Fatalf("exit=%d %s", exit, out)
	}
	requireAll(t, log, `"reason":"secret_in_workspace"`, `"path":"new.txt"`)
}

// The search is reported as incomplete: the start commit is unknown, HEAD is
// not that commit, the index holds other content, or Git warned.
//
// roadmap: F3.8-AC11
func TestRunsResumeReportsAnIncompleteSearchOfWhatOnlyGitHolds(t *testing.T) {
	for name, c := range map[string]struct {
		how    cut
		reason string
	}{
		"the commit of the start is unknown": {cut{left: "new.txt", then: commitLeft}, "run_start_commit_unknown"},
		"the graph is in another repository": {cut{left: "new.txt", then: "/bin/rm new.txt; ", graphForeign: true}, "run_start_commit_unknown"},
		"a linked .gitignore":                {cut{left: "new.txt", then: "/bin/rm new.txt; /bin/mkdir s; /bin/ln -s nowhere s/.gitignore; ", graphInside: true}, "git_warned_while_listing"},
		"committed and removed":              {cut{left: "new.txt", then: commitLeft + "/bin/rm new.txt; ", graphInside: true}, "commits_since_run_start_not_searched"},
		"staged and removed":                 {cut{left: "new.txt", then: "/usr/bin/git add new.txt; /bin/rm new.txt; ", graphInside: true}, "staged_content_not_searched"},
	} {
		t.Run(name, func(t *testing.T) {
			c.how.mode = "enforce"
			run := newCutShellRun(t, c.how)
			exit, out, log := run.resume(t)
			if exit != exitOK || !run.ranAgain(t) || strings.Contains(log, "no_secret_in_changed_files") {
				t.Fatalf("exit=%d %s %s", exit, out, log)
			}
			requireAll(t, log, "secret_scan_incomplete", c.reason)
		})
	}
}

// Git skips a folder it cannot open and only warns.
//
// roadmap: F3.8-AC11
func TestRunsResumeBlocksOverAFolderItCannotOpen(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens every folder")
	}
	for name, folder := range map[string]string{"untracked": "ud", "ignored": "ig"} {
		t.Run(name, func(t *testing.T) {
			run := newCutShellRun(t, cut{mode: "enforce", left: folder + "/a", then: "/bin/chmod 0 " + folder + "; "})
			dir := filepath.Dir(run.left)
			t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
			exit, out, log := run.resume(t)
			if exit == exitOK || run.ranAgain(t) {
				t.Fatalf("exit=%d %s %s", exit, out, log)
			}
			requireAll(t, log, `"reason":"scan_unobserved"`)
			requireAll(t, out, "a folder of its workspace could not be opened", "This run is now finished")
		})
	}
}

// roadmap: F3.8-AC11
func TestRunsResumeNamesTheFileItCannotRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	run := newCutShellRun(t, cut{mode: "enforce", left: "notes.txt", then: "/bin/chmod 0 notes.txt; "})
	exit, out, _ := run.resume(t)
	if exit == exitOK || run.ranAgain(t) {
		t.Fatalf("exit=%d %s", exit, out)
	}
	requireAll(t, out, `notes.txt`, "could not be read", "make it readable or remove it")
}

// roadmap: F3.8-AC11
func TestRunsResumeInAuditModeRecordsTheLeftSecretAndRunsTheNode(t *testing.T) {
	run := newCutShellRun(t, cut{mode: "audit", left: ".env"})
	exit, out, log := run.resume(t)
	if exit != exitOK || !run.ranAgain(t) {
		t.Fatalf("exit=%d %s %s", exit, out, log)
	}
	requireAll(t, log, `"outcome":"recorded"`, `"path":".env"`)
}

// roadmap: F3.8-AC11
func TestRunsResumeRunsANodeWhoseLeftFileNoLongerHoldsTheSecret(t *testing.T) {
	run := newCutShellRun(t, cut{mode: "enforce", left: ".env"})
	writeTestFile(t, run.left, "token=\n")
	exit, out, _ := run.resume(t)
	if exit != exitOK || !run.ranAgain(t) {
		t.Fatalf("exit=%d %s", exit, out)
	}
	requireAll(t, out, "secrets_not_compared")
}
