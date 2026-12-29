//go:build linux || darwin

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/store"
)

// F3.3 T9 over T6: isolated runs through the route. The fixture is in
// resume_isolation_unix_test.go.

// crashedIsolatedServe runs f under `serve --resumable` until the node "a"
// kills the server.
func crashedIsolatedServe(t *testing.T, f isolatedRun) string {
	t.Helper()
	writeText(t, filepath.Join(f.marks, "die-a"), "")
	child, served := serveChild(t, f.dir, "--worktree-root", f.root)
	status, body := served.call(t, "POST", "/runs", `{"graph_path":`+quote(f.graph)+`}`)
	var started struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal([]byte(body), &started); err != nil || status != http.StatusAccepted {
		t.Fatalf("%d %s", status, body)
	}
	for range child.lines { // ends with the server
	}
	if err := child.cmd.Wait(); err == nil {
		t.Fatal("the server was not killed")
	}
	awaitRecordedEnd(t, f.dir) // the node that killed the server dies right after it
	return started.RunID
}

func TestResumeAPIOfAnIsolatedRunAfterACrashOfServe(t *testing.T) {
	want := uninterrupted(t)
	f := newIsolatedRun(t)
	id := crashedIsolatedServe(t, f)
	abandoned := f.worktrees(t)
	if len(abandoned) != 1 {
		t.Fatalf("worktrees after the crash: %v", abandoned)
	}
	served := serveStore(t, f.store())
	refused := requireSameRefusal(t, f.store(), served, id, "uncertain", nil)
	if refused.Error.Code != string(resume.CodeUncertainNodes) || !strings.Contains(refused.Error.Message, `in "retry"`) ||
		!strings.Contains(refused.Error.Message, "deletes its worktree "+strconv.Quote(abandoned[0])) {
		t.Fatalf("%s", refused.body)
	}
	// roadmap: F3.3a-AC4
	if want := []cliStep{{NodeID: "a", DeletesWorktree: abandoned[0]}}; !slices.Equal(refused.Steps, want) {
		t.Fatalf("steps %+v, want %+v", refused.Steps, want)
	}
	answer := postResume(t, served, id, `{"retry":["a"]}`)
	discards := func(w cliWarning) bool {
		return w.Code == resume.WarnWorktreeDiscard && strings.Contains(w.Text, strconv.Quote(abandoned[0]))
	}
	if answer.status != http.StatusAccepted || !slices.ContainsFunc(answer.Warnings, discards) {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
	awaitServedEnd(t, served, id)
	requireStream(t, served, f.store(), id)
	if got := f.tree(t, id); got != want { // tree requires one merge per unit
		t.Fatalf("tree %s, the uninterrupted run made %s", got, want)
	}
	if left := f.worktrees(t); len(left) != 0 {
		t.Fatalf("worktrees left: %v", left)
	}
}

func TestResumeAPIRefusesTheRefsLikeTheCommand(t *testing.T) {
	unitRef := func(t *testing.T, f isolatedRun, id string) string {
		return isolationGit(t, f.source, "for-each-ref", "--format=%(refname)", "refs/tarmind/"+id+"/units")
	}
	lock := func(t *testing.T, f isolatedRun, ref string) {
		writeText(t, filepath.Join(f.source, ".git", filepath.FromSlash(ref)+".lock"), "")
	}
	cases := map[string]func(t *testing.T, f isolatedRun, id string){
		"moved by hand": func(t *testing.T, f isolatedRun, id string) {
			isolationGit(t, f.source, "update-ref", f.ref(id), f.base)
		},
		"symbolic ref": func(t *testing.T, f isolatedRun, id string) {
			isolationGit(t, f.source, "symbolic-ref", f.ref(id), "HEAD")
		},
		"integration lock": func(t *testing.T, f isolatedRun, id string) { lock(t, f, f.ref(id)) },
		"unit lock":        func(t *testing.T, f isolatedRun, id string) { lock(t, f, unitRef(t, f, id)) },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			f := newIsolatedRun(t)
			crash(t, &afterIntegrate, f.runArgs()...)
			id := onlyRunID(t, f.dir)
			edit(t, f, id)
			before := f.state(t, id)
			answer := requireSameRefusal(t, f.store(), serveStore(t, f.store()), id, name, []string{"--retry", "a"})
			if answer.Error.Code != string(resume.CodeWorkspaceMissing) || f.state(t, id) != before {
				t.Fatalf("%s", answer.body)
			}
		})
	}
}

// A reset that fails after run_resumed reaches the client that got 202, leaves
// the run interrupted and not live, and the next resume continues it.
func TestResumeAPIThatStopsAfterRunResumed(t *testing.T) {
	f := newIsolatedRun(t)
	crash(t, &afterIntegrate, f.runArgs()...)
	id := onlyRunID(t, f.dir)
	served := serveStore(t, f.store())
	path := os.Getenv("PATH")
	failing := beforeReset
	failing.fails = true
	t.Setenv("PATH", killingGit(t, failing)+string(os.PathListSeparator)+path)
	if answer := postResume(t, served, id, `{"retry":["a"]}`); answer.status != http.StatusAccepted {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
	stream := openStream(t, served, id)
	var seen []string
	for stream.lines.Scan() {
		seen = append(seen, stream.lines.Text())
	}
	t.Setenv("PATH", path)
	if text := strings.Join(seen, "\n"); !strings.Contains(text, "event: error") || !strings.Contains(text, `"code":"resume_stopped"`) || !strings.Contains(text, "stays interrupted") {
		t.Fatalf("%s", text)
	}
	requireStoppedRun(t, served, f.store(), id)
	if answer := postResume(t, served, id, `{"retry":["a"]}`); answer.status != http.StatusAccepted {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
	awaitServedEnd(t, served, id)
	f.tree(t, id)
}

// requireStoppedRun requires the server to show the run as not executing.
func requireStoppedRun(t *testing.T, served *servedAPI, s store.Store, id string) {
	t.Helper()
	status, run := served.call(t, "GET", "/runs/"+id, "")
	if status != http.StatusOK || !strings.Contains(run, `"status":"`+store.StatusInterrupted+`"`) || !strings.Contains(run, "stays interrupted") {
		t.Fatalf("%d %s", status, run)
	}
	if status, body := served.call(t, "POST", "/runs/"+id+"/cancel", ""); status != http.StatusConflict || !strings.Contains(body, "run_not_active") {
		t.Fatalf("%d %s", status, body)
	}
	if runLocked(t, s, id) {
		t.Fatal("the run stayed locked")
	}
}
