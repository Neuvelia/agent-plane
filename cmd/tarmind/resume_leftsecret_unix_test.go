//go:build linux || darwin

package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
	"github.com/Neuvelia/tarmind/internal/store"
)

const leftKey = "tk-left-by-the-killed-node"

// cutShellRun is a resumable run of the accepted node ready and then of a Shell
// node with a secret, killed after that one wrote its secret into the file left.
// Its first command line writes the file and waits; any later one only leaves
// the marker again. ready adds a line to accepted each time it runs.
type cutShellRun struct {
	store                                 store.Store
	id, workspace, left, marker, accepted string
}

// cut is how one killed run is set up: the value is written to left, then is
// the shell that runs after it, before is the content .env has when the run
// starts, and graphInside puts the graph file in the
// repository the node works in, graphForeign in one of its own.
type cut struct {
	mode, left, then, before  string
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
	if how.before != "" {
		writeTestFile(t, filepath.Join(workspace, ".env"), how.before)
	}
	if how.graphForeign {
		commitElsewhere(t, filepath.Dir(graph))
	}
	markers := t.TempDir()
	left := how.left
	run := cutShellRun{store: store.Store{Dir: t.TempDir()}, workspace: workspace, left: filepath.Join(workspace, left),
		marker: filepath.Join(markers, "again"), accepted: filepath.Join(markers, "accepted")}
	script := "if [ -e " + strconv.Quote(filepath.Join(markers, "first")) + " ]; then : >" + strconv.Quote(run.marker) + "; exit 0; fi; : >" +
		strconv.Quote(filepath.Join(markers, "first")) + "; /bin/mkdir -p " + strconv.Quote(filepath.Dir(left)) +
		`; printf 'token=%s\n' "$TOKEN" >` + strconv.Quote(left) + "; " + how.then + h.script()
	writeTestFile(t, graph, "schema_version: 0\nid: left-secret\ninputs: {}\nsecrets:\n  login: {secret_ref: env/TARMIND_TEST_LOGIN}\n"+
		"policy: {mode: "+how.mode+", defaults: {network: on}}\nnodes:\n  ready:\n    type: shell\n    config: {command: /bin/sh, args: [-c, "+
		strconv.Quote("echo ran >>"+strconv.Quote(run.accepted)+"; printf go")+"]}\n    outputs: {stdout: {type: string, required: true}}\n"+
		"  write:\n    type: shell\n    inputs: {go: {type: string, required: true}}\n    config: {command: /bin/sh, args: [-c, "+
		strconv.Quote(script)+"], cwd: "+strconv.Quote(workspace)+", input_env: {go: GO}, secret_env: {TOKEN: login}}\n"+
		"edges:\n  - {from: ready.outputs.stdout, to: write.inputs.go}\noutputs: {}\n")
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

// requireRefused resumes with the command, which refuses, names each of files,
// starts nothing and leaves the run as it was. It returns the text of the
// refusal.
func (r cutShellRun) requireRefused(t *testing.T, files ...string) string {
	t.Helper()
	requireCommandRefused(t, r.store, r.id, refusalCase{args: []string{"--retry", "write"}, exit: exitRun, code: resume.CodeSecretSearch, message: "resume again"})
	_, document, errOut := resumeJSON(t, r.store, r.id, "--retry", "write")
	r.requireNoValue(t, document.Error.Message, errOut, fmt.Sprint(document.Error.Paths))
	r.requireInterrupted(t)
	var want []cliPath
	for _, file := range files {
		want = append(want, cliPath{NodeID: "write", Path: file})
	}
	if !slices.Equal(document.Error.Nodes, []string{"write"}) || !slices.Equal(document.Error.Paths, want) {
		t.Fatalf("error = %+v", document.Error)
	}
	return document.Error.Message
}

// requireInterrupted holds that the run is unfinished and nothing ran again.
func (r cutShellRun) requireInterrupted(t *testing.T) {
	t.Helper()
	record, err := r.store.Read(r.id)
	if err != nil || record.Summary.Status != store.StatusInterrupted || r.ranAgain(t) {
		t.Fatalf("err=%v status=%s ran=%t", err, record.Summary.Status, r.ranAgain(t))
	}
}

// requireResumed resumes the run to its end; the accepted node is not repeated.
func (r cutShellRun) requireResumed(t *testing.T) {
	t.Helper()
	exit, out, _ := r.resume(t)
	accepted, err := os.ReadFile(r.accepted)
	if exit != exitOK || !r.ranAgain(t) || err != nil || string(accepted) != "ran\n" {
		t.Fatalf("exit=%d ready=%q %v %s", exit, accepted, err, out)
	}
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
// The refusal costs nothing: without the value the same run goes on.
//
// roadmap: F3.8-AC11
func TestRunsResumeRefusesANodeThatWroteItsSecretBeforeItWasKilled(t *testing.T) {
	for name, left := range map[string]string{"ignored": ".env", "untracked": "notes.txt", "tracked": "tracked.txt"} {
		t.Run(name, func(t *testing.T) {
			run := newCutShellRun(t, cut{mode: "enforce", left: left})
			requireAll(t, run.requireRefused(t, left), `node write: secret_in_workspace "`+left+`"`, "accepted work is kept")
			writeTestFile(t, run.left, "token=\n")
			run.requireResumed(t)
		})
	}
}

// A project file that held the key before the run refuses the resume as well:
// the search does not know who wrote it.
//
// roadmap: F3.8-AC11
func TestRunsResumeRefusesOverAFileThatHeldTheKeyBeforeTheRun(t *testing.T) {
	run := newCutShellRun(t, cut{mode: "enforce", left: "notes.txt", then: "/bin/rm notes.txt; ", before: "LOGIN=" + leftKey + "\n"})
	requireAll(t, run.requireRefused(t, ".env"), "does not say who wrote a file")
	writeTestFile(t, filepath.Join(run.workspace, ".env"), "LOGIN=\n")
	run.requireResumed(t)
}

// A name that holds the value is never shown.
//
// roadmap: F3.8-AC11
func TestRunsResumeWithholdsAFileNameThatHoldsTheSecret(t *testing.T) {
	run := newCutShellRun(t, cut{mode: "enforce", left: "notes.txt", then: "/bin/rm notes.txt; "})
	named := filepath.Join(run.workspace, "copy-"+leftKey+".txt")
	writeTestFile(t, named, "nothing\n")
	requireAll(t, run.requireRefused(t, secrets.WithheldPath), "has the value in its name")
	if err := os.Remove(named); err != nil {
		t.Fatal(err)
	}
	run.requireResumed(t)
}

// The route refuses with the same code, lists and text, and the run can still
// be resumed through it.
//
// roadmap: F3.8-AC11
func TestServeRefusesAResumeOverTheSecret(t *testing.T) {
	run := newCutShellRun(t, cut{mode: "enforce", left: ".env"})
	before := logBytes(t, run.store, run.id)
	served := serveStore(t, run.store)
	answer := postResume(t, served, run.id, `{"retry":["write"]}`)
	if answer.status != http.StatusConflict || answer.Error.Code != string(resume.CodeSecretSearch) ||
		!slices.Equal(answer.Nodes, []string{"write"}) || !slices.Equal(answer.Paths, []cliPath{{NodeID: "write", Path: ".env"}}) {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
	requireAll(t, answer.Error.Message, `".env"`, "resume again", "accepted work is kept")
	run.requireNoValue(t, answer.body)
	run.requireInterrupted(t)
	if after := logBytes(t, run.store, run.id); after != before {
		t.Fatalf("a refusal changed the log:\n%q", after)
	}
	writeTestFile(t, run.left, "token=\n")
	if answer := postResume(t, served, run.id, `{"retry":["write"]}`); answer.status != http.StatusAccepted {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
	openStream(t, served, run.id).until(t, nil)
	if !run.ranAgain(t) {
		t.Fatal("the node did not run")
	}
}

const commitLeft = "/usr/bin/git add new.txt; /usr/bin/git -c user.name=n -c user.email=n@example.invalid commit -qm left; "

// The run recorded the commit it started from in the repository of its graph,
// so a file the node committed is compared with that commit.
//
// roadmap: F3.8-AC11
func TestRunsResumeRefusesANodeThatCommittedItsSecretBeforeItWasKilled(t *testing.T) {
	run := newCutShellRun(t, cut{mode: "enforce", left: "new.txt", then: commitLeft, graphInside: true})
	run.requireRefused(t, "new.txt")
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
func TestRunsResumeRefusesOverAFolderItCannotOpen(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens every folder")
	}
	for name, folder := range map[string]string{"untracked": "ud", "ignored": "ig"} {
		t.Run(name, func(t *testing.T) {
			run := newCutShellRun(t, cut{mode: "enforce", left: folder + "/a", then: "/bin/chmod 0 " + folder + "; "})
			dir := filepath.Dir(run.left)
			t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
			requireAll(t, run.requireRefused(t), "scan_unobserved", "a folder of its workspace could not be opened")
		})
	}
}

// roadmap: F3.8-AC11
func TestRunsResumeNamesTheFileItCannotRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	run := newCutShellRun(t, cut{mode: "enforce", left: "notes.txt", then: "/bin/chmod 0 notes.txt; "})
	requireAll(t, run.requireRefused(t, "notes.txt"), `scan_unobserved "notes.txt"`, "readable")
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
