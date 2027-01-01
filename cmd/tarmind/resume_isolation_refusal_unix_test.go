//go:build linux || darwin

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/store"
)

// F3.3 T6: what a resume of isolated units deletes, keeps and refuses. The
// fixture is in resume_isolation_unix_test.go.

func TestResumeDiscardsUncertainWorktreeBeforeRetry(t *testing.T) {
	for retain, releases := range map[string]int{"never": 1, "failed": 0, "always": 0} {
		t.Run(retain, func(t *testing.T) {
			f := newIsolatedRun(t)
			writeText(t, filepath.Join(f.marks, "die-a"), "")
			crash(t, nil, f.runArgs("--retain-worktrees", retain)...)
			abandoned := f.worktrees(t)
			if len(abandoned) != 1 {
				t.Fatalf("worktrees after the crash: %v", abandoned)
			}
			id, _ := f.resumeToEnd(t)
			if _, err := os.Lstat(abandoned[0]); !os.IsNotExist(err) {
				t.Fatalf("the abandoned worktree is still there: %v", err)
			}
			if got := len(releasesOf(t, f.store(), id, abandoned[0])); got != releases {
				t.Fatalf("%d releases of the abandoned worktree, want %d", got, releases)
			}
			// --worktree-root and --retain-worktrees are the recorded ones.
			if left := f.worktrees(t); (retain == "always") != (len(left) == 2) {
				t.Fatalf("worktrees left with %s: %v", retain, left)
			}
		})
	}
}

func releasesOf(t *testing.T, s store.Store, id, path string) []events.WorkspaceReleasedPayload {
	t.Helper()
	record, err := s.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	var found []events.WorkspaceReleasedPayload
	for _, e := range record.Events {
		if p, ok := e.Payload.(events.WorkspaceReleasedPayload); ok && p.Path == path {
			found = append(found, p)
		}
	}
	return found
}

// What cannot be proven to be the run's own stays, is reported like a worktree a
// live run could not remove, and does not stop the retry.
func TestResumeKeepsAForeignWorktreeDirectory(t *testing.T) {
	cases := map[string]func(t *testing.T, dir, outside string){
		"edited .git file": func(t *testing.T, dir, outside string) {
			writeText(t, filepath.Join(dir, ".git"), "gitdir: "+outside+"\n")
		},
		"symlink": func(t *testing.T, dir, outside string) {
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, dir); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, damage := range cases {
		t.Run(name, func(t *testing.T) {
			f := newIsolatedRun(t)
			writeText(t, filepath.Join(f.marks, "die-a"), "")
			crash(t, nil, f.runArgs()...)
			abandoned, outside := f.worktrees(t)[0], canonicalDir(t)
			writeText(t, filepath.Join(outside, "precious.txt"), "mine\n")
			damage(t, abandoned, outside)
			id, document := f.resumeToEnd(t)
			retained := string(document.Isolation)
			if !strings.Contains(retained, abandoned) || !strings.Contains(retained, "cannot prove that this is the run's own") {
				t.Fatalf("the result does not name the kept directory: %s", retained)
			}
			if _, err := os.Stat(filepath.Join(outside, "precious.txt")); err != nil {
				t.Fatalf("a foreign file is gone: %v", err)
			}
			if _, err := os.Lstat(abandoned); err != nil {
				t.Fatalf("the directory is gone: %v", err)
			}
			got := releasesOf(t, f.store(), id, abandoned)
			if len(got) != 1 || got[0].Action != events.WorkspaceRetained || got[0].CleanupError != "not_proven" {
				t.Fatalf("releases: %+v", got)
			}
		})
	}
}

// A recorded path that is not the derived one is never deleted.
func TestResumeIgnoresARecordedPathElsewhere(t *testing.T) {
	f := newIsolatedRun(t)
	writeText(t, filepath.Join(f.marks, "die-a"), "")
	crash(t, nil, f.runArgs()...)
	id, abandoned, outside := onlyRunID(t, f.dir), f.worktrees(t)[0], canonicalDir(t)
	writeText(t, filepath.Join(outside, "precious.txt"), "mine\n")
	rewrite(t, filepath.Join(f.dir, id, "events.jsonl"), func(log string) string {
		return strings.ReplaceAll(log, strconv.Quote(abandoned), strconv.Quote(outside))
	})
	f.resumeToEnd(t)
	if _, err := os.Stat(filepath.Join(outside, "precious.txt")); err != nil {
		t.Fatalf("a foreign file is gone: %v", err)
	}
	if _, err := os.Lstat(abandoned); !os.IsNotExist(err) {
		t.Fatalf("the worktree of the derived path is still there: %v", err)
	}
}

// requireUntouched resumes with --retry a and requires a workspace refusal that
// changes neither the log nor the repository nor the worktrees.
func (f isolatedRun) requireUntouched(t *testing.T, id, says string) {
	t.Helper()
	before := f.state(t, id) + strings.Join(f.worktrees(t), "\n")
	code, document, errout := resumeJSON(t, f.store(), id, "--retry", "a")
	if code != exitRun || document.Error == nil || document.Error.Code != resume.CodeWorkspaceMissing || !strings.Contains(document.Error.Message, says) {
		t.Fatalf("code=%d %+v %s; want %q", code, document.Error, errout, says)
	}
	if after := f.state(t, id) + strings.Join(f.worktrees(t), "\n"); after != before {
		t.Fatalf("a refusal changed something:\n%s\n%s", before, after)
	}
}

func TestResumeRefusesUnknownIntegrationTip(t *testing.T) {
	cases := map[string]struct {
		edit func(*testing.T, isolatedRun, string)
		says string
	}{
		"moved by hand": {func(t *testing.T, f isolatedRun, id string) {
			isolationGit(t, f.source, "update-ref", f.ref(id), f.base)
		}, "not in a state the event log explains: it points to "},
		"symbolic ref": {func(t *testing.T, f isolatedRun, id string) {
			isolationGit(t, f.source, "symbolic-ref", f.ref(id), "HEAD")
		}, "symbolic ref"},
		"lock file": {func(t *testing.T, f isolatedRun, id string) {
			writeText(t, filepath.Join(f.source, ".git", filepath.FromSlash(f.ref(id))+".lock"), "")
		}, "integrated.lock"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newIsolatedRun(t)
			crash(t, &afterIntegrate, f.runArgs()...)
			id := onlyRunID(t, f.dir)
			c.edit(t, f, id)
			f.requireUntouched(t, id, c.says)
		})
	}
}

func TestResumeRefusesMissingWorkspace(t *testing.T) {
	cases := map[string]struct {
		damage func(*testing.T, isolatedRun)
		says   string
	}{
		"base commit gone": {func(t *testing.T, f isolatedRun) {
			if err := os.Remove(filepath.Join(f.source, ".git", "objects", f.base[:2], f.base[2:])); err != nil {
				t.Fatal(err)
			}
		}, ""},
		"repository replaced": {func(t *testing.T, f isolatedRun) {
			if err := os.RemoveAll(filepath.Join(f.source, ".git")); err != nil {
				t.Fatal(err)
			}
			isolationGit(t, f.source, "init", "-q")
			isolationGit(t, f.source, "add", "base.txt")
			isolationGit(t, f.source, "commit", "-qm", "another")
		}, "base commit"},
		"repository gone": {func(t *testing.T, f isolatedRun) {
			if err := os.RemoveAll(filepath.Join(f.source, ".git")); err != nil {
				t.Fatal(err)
			}
		}, "source repository"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newIsolatedRun(t)
			writeText(t, filepath.Join(f.marks, "die-a"), "")
			crash(t, nil, f.runArgs()...)
			id := onlyRunID(t, f.dir)
			log, left := logBytes(t, f.store(), id), f.worktrees(t)
			c.damage(t, f)
			code, document, errout := resumeJSON(t, f.store(), id, "--retry", "a")
			if code != exitRun || document.Error == nil || document.Error.Code != resume.CodeWorkspaceMissing || !strings.Contains(document.Error.Message, c.says) {
				t.Fatalf("code=%d %+v %s", code, document.Error, errout)
			}
			if logBytes(t, f.store(), id) != log || !slices.Equal(f.worktrees(t), left) {
				t.Fatal("a refusal changed the run or a worktree")
			}
		})
	}
}

// A resume that only finishes the run leaves the ref where it is, says so, and
// treats the worktree of the uncertain unit by the recorded setting.
func TestResumeThatOnlyFinishesAnIsolatedRun(t *testing.T) {
	for retain, kept := range map[string]bool{"never": false, "failed": true, "always": true} {
		t.Run(retain, func(t *testing.T) {
			f := newIsolatedRun(t)
			crash(t, &afterIntegrate, f.runArgs("--retain-worktrees", retain, "--run-timeout", "1h")...)
			id := onlyRunID(t, f.dir)
			ahead := isolationGit(t, f.source, "rev-parse", f.ref(id))
			abandoned := f.worktrees(t)[0]
			editManifest(t, f.store(), id, func(m map[string]any) { m["run_timeout_ns"] = 1 })
			startedAt(t, f.store(), id, longAgo)
			code, document, errout := resumeJSON(t, f.store(), id)
			if code != exitRunTimeout || !slices.Contains(warningNames(document), warnRefUntouched) || !strings.Contains(errout, ahead) {
				t.Fatalf("code=%d %+v %s", code, document, errout)
			}
			if got := isolationGit(t, f.source, "rev-parse", f.ref(id)); got != ahead {
				t.Fatalf("the ref moved to %s", got)
			}
			got := releasesOf(t, f.store(), id, abandoned)
			if _, err := os.Lstat(abandoned); (err == nil) != kept || len(got) != 1 || (got[0].Action == events.WorkspaceRetained) != kept {
				t.Fatalf("kept=%v: %v %+v", kept, err, got)
			}
		})
	}
}

// A reset that fails after run_resumed starts no node and overwrites nothing;
// the run stays interrupted and the next resume continues it.
func TestResumeThatCannotResetTheRefStaysInterrupted(t *testing.T) {
	want := uninterrupted(t)
	f := newIsolatedRun(t)
	crash(t, &afterIntegrate, f.runArgs()...)
	id := onlyRunID(t, f.dir)
	ahead := isolationGit(t, f.source, "rev-parse", f.ref(id))
	path := os.Getenv("PATH")
	failing := beforeReset
	failing.fails = true
	t.Setenv("PATH", killingGit(t, failing)+string(os.PathListSeparator)+path)
	code, document, errout := resumeJSON(t, f.store(), id, "--retry", "a")
	t.Setenv("PATH", path)
	if code != exitRun || document.Error == nil || !strings.Contains(document.Error.Message, "stays interrupted") {
		t.Fatalf("code=%d %+v %s", code, document.Error, errout)
	}
	record, err := f.store().Read(id)
	if err != nil {
		t.Fatal(err)
	}
	last := record.Events[len(record.Events)-1]
	if record.Summary.Status != store.StatusInterrupted || last.Type != events.RunResumed {
		t.Fatalf("status %s, last event %s", record.Summary.Status, last.Type)
	}
	if got := isolationGit(t, f.source, "rev-parse", f.ref(id)); got != ahead {
		t.Fatalf("the ref moved to %s", got)
	}
	f.requireResumedLike(t, want)
}

// A lock on the unit ref that the retry would write is found before anything is
// written.
func TestResumeRefusesALockedUnitRef(t *testing.T) {
	f := newIsolatedRun(t)
	crash(t, &afterIntegrate, f.runArgs()...)
	id := onlyRunID(t, f.dir)
	unit := isolationGit(t, f.source, "for-each-ref", "--format=%(refname)", "refs/tarmind/"+id+"/units")
	writeText(t, filepath.Join(f.source, ".git", filepath.FromSlash(unit)+".lock"), "")
	f.requireUntouched(t, id, ".lock")
}

// Isolated Agent nodes take the same way as Shell nodes: their workspace is the
// source repository, their adapter is restored and both units run concurrently.
func TestResumeOfIsolatedAgentNodes(t *testing.T) {
	f := newIsolationFixture(t, false)
	dir := t.TempDir()
	crash(t, &afterIntegrate, f.args("--resumable", "--store-dir", dir, "--max-concurrency", "2")...)
	s, id := store.Store{Dir: dir}, onlyRunID(t, dir)
	code, document, errout := resumeJSON(t, s, id)
	if document.Error == nil || document.Error.Code != resume.CodeUncertainNodes {
		t.Fatalf("code=%d %+v %s", code, document.Error, errout)
	}
	retry := recordedFlags(t, s, id)
	for _, node := range document.Error.Nodes {
		retry = append(retry, "--retry", node)
	}
	if code, document, errout = resumeJSON(t, s, id, retry...); code != exitOK {
		t.Fatalf("code=%d %+v %s", code, document.Error, errout)
	}
	files := isolationGit(t, f.source, "ls-tree", "-r", "--name-only", "refs/tarmind/"+id+"/integrated")
	if files != "a.txt\nb.txt\nbase.txt" {
		t.Fatalf("integrated files %q", files)
	}
	if merges := strings.Fields(isolationGit(t, f.source, "rev-list", "--first-parent", "HEAD..refs/tarmind/"+id+"/integrated")); len(merges) != 2 {
		t.Fatalf("%d integrations", len(merges))
	}
}

// The operator is told where the work is that --retry deletes, before and when
// it is deleted, whatever the retention setting.
func TestResumeSaysWhatRetryDeletes(t *testing.T) {
	f := newIsolatedRun(t)
	writeText(t, filepath.Join(f.marks, "die-a"), "")
	crash(t, nil, f.runArgs("--retain-worktrees", "always")...)
	id, abandoned := onlyRunID(t, f.dir), f.worktrees(t)[0]
	code, document, errout := resumeJSON(t, f.store(), id)
	if code != exitRun || document.Error == nil || !strings.Contains(document.Error.Message, "deletes its worktree "+strconv.Quote(abandoned)) {
		t.Fatalf("code=%d %+v %s", code, document.Error, errout)
	}
	code, document, errout = resumeJSON(t, f.store(), id, "--retry", "a")
	if code != exitOK || !slices.Contains(warningNames(document), resume.WarnWorktreeDiscard) ||
		!strings.Contains(errout, "warning: worktree_discard: node a: its worktree "+strconv.Quote(abandoned)) {
		t.Fatalf("code=%d %v %s", code, warningNames(document), errout)
	}
}

// Nothing is claimed about a directory that will not be deleted.
func TestResumeClaimsNoDeletionOfAForeignDirectory(t *testing.T) {
	f := newIsolatedRun(t)
	writeText(t, filepath.Join(f.marks, "die-a"), "")
	crash(t, nil, f.runArgs()...)
	writeText(t, filepath.Join(f.worktrees(t)[0], ".git"), "gitdir: "+canonicalDir(t)+"\n")
	_, document, errout := resumeJSON(t, f.store(), onlyRunID(t, f.dir))
	if document.Error == nil || strings.Contains(document.Error.Message, "deletes") {
		t.Fatalf("%+v %s", document.Error, errout)
	}
}

// The worktree of a kept node that was not released is named and left alone.
func TestResumeNamesTheWorktreeAnEarlierProcessDidNotRelease(t *testing.T) {
	f := newIsolatedRun(t)
	crash(t, &beforeRemove, f.runArgs()...)
	path := f.worktrees(t)[0]
	_, document := f.resumeToEnd(t)
	found := false
	for _, w := range *document.Warnings {
		found = found || w.Code == resume.WarnWorktreeLeft && strings.Contains(w.Text, "node a: the worktree "+strconv.Quote(path))
	}
	if !found {
		t.Fatalf("warnings %v", *document.Warnings)
	}
	if _, err := os.Stat(filepath.Join(path, "a.txt")); err != nil {
		t.Fatalf("the worktree was touched: %v", err)
	}
}

// A finishing resume with nothing left to release creates no worktree root.
func TestFinishingResumeCreatesNoWorktreeRoot(t *testing.T) {
	f := newIsolatedRun(t)
	crash(t, &afterIntegrate, f.runArgs("--run-timeout", "1h")...)
	id := onlyRunID(t, f.dir)
	editManifest(t, f.store(), id, func(m map[string]any) { m["run_timeout_ns"] = 1 })
	startedAt(t, f.store(), id, longAgo)
	if err := os.RemoveAll(f.root); err != nil {
		t.Fatal(err)
	}
	if code, document, errout := resumeJSON(t, f.store(), id); code != exitRunTimeout {
		t.Fatalf("code=%d %+v %s", code, document.Error, errout)
	}
	if _, err := os.Lstat(f.root); !os.IsNotExist(err) {
		t.Fatalf("the worktree root was created: %v", err)
	}
}

// The path of a worktree passes the mask of the values the run redacts, in the
// text and in the steps, and the route answers the same.
//
// roadmap: F3.3a-AC4
func TestResumeRefusalMasksTheWorktreePath(t *testing.T) {
	const value = "hushhushvalue"
	f := newIsolatedRun(t)
	parent := canonicalDir(t)
	f.root = filepath.Join(parent, value)
	t.Setenv("RESUME_MASKED", value)
	writeText(t, filepath.Join(f.marks, "die-a"), "")
	crash(t, nil, f.runArgs("--redact-env", "RESUME_MASKED")...)
	shown := filepath.Join(parent, maskedText, filepath.Base(f.worktrees(t)[0]))
	requireHiddenWorktree(t, f, value, shown)
}

// While a secret of the graph is not set no path is shown, but the steps still
// say that a worktree is deleted.
//
// roadmap: F3.3a-AC4
func TestResumeRefusalHidesTheWorktreePathWhileASecretIsMissing(t *testing.T) {
	const value = "hushhushvalue"
	f := newIsolatedRun(t)
	f.root = filepath.Join(canonicalDir(t), value)
	graph, err := os.ReadFile(f.graph)
	if err != nil {
		t.Fatal(err)
	}
	writeText(t, f.graph, strings.Replace(string(graph), "\nnodes:\n", "\nsecrets:\n  token: {secret_ref: env/AP_WORKTREE_SECRET}\nnodes:\n  s:\n    type: shell\n    config: {command: /bin/sh, args: [-c, \"true\"], secret_env: {TOKEN: token}}\n", 1))
	t.Setenv("AP_WORKTREE_SECRET", value)
	writeText(t, filepath.Join(f.marks, "die-a"), "")
	crash(t, nil, f.runArgs("--max-concurrency", "1")...)
	if err := os.Unsetenv("AP_WORKTREE_SECRET"); err != nil {
		t.Fatal(err)
	}
	requireHiddenWorktree(t, f, value, maskedText)
}

// requireHiddenWorktree requires the command and the route to refuse the run of
// f without value anywhere, and to show the worktree that node a loses as shown.
func requireHiddenWorktree(t *testing.T, f isolatedRun, value, shown string) {
	t.Helper()
	id := onlyRunID(t, f.dir)
	_, out, errout := resumeCLI(t, f.store(), id, "--json")
	if !strings.Contains(out, "deletes its worktree") || strings.Contains(out+errout, value) {
		t.Fatalf("%s %s", out, errout)
	}
	answer := requireSameRefusal(t, f.store(), serveStore(t, f.store()), id, "uncertain", nil)
	step := slices.IndexFunc(answer.Steps, func(s cliStep) bool { return s.NodeID == "a" })
	if strings.Contains(answer.body, value) || step < 0 || answer.Steps[step].DeletesWorktree != shown {
		t.Fatalf("want %q: %s", shown, answer.body)
	}
}

// A worktree that is gone is not named, although no release was recorded.
func TestResumeNamesNoWorktreeThatIsGone(t *testing.T) {
	f := newIsolatedRun(t)
	crash(t, &beforeRemove, f.runArgs()...)
	if err := os.RemoveAll(f.worktrees(t)[0]); err != nil {
		t.Fatal(err)
	}
	_, document := f.resumeToEnd(t)
	if slices.Contains(warningNames(document), resume.WarnWorktreeLeft) {
		t.Fatalf("warnings %v", *document.Warnings)
	}
}
