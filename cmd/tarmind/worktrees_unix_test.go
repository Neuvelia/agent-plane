//go:build linux || darwin

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/app/cleanup"
	"github.com/Neuvelia/tarmind/internal/store"
)

// cleanupFixture is a source repository that ignores *.log, a store and a
// worktree root.
type cleanupFixture struct{ source, root, store string }

func newCleanupFixture(t *testing.T) cleanupFixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := cleanupFixture{source: filepath.Join(base, "source"), root: filepath.Join(base, "worktrees"), store: filepath.Join(base, "store")}
	f.initRepository(t, f.source)
	return f
}

func (cleanupFixture) initRepository(t *testing.T, dir string) {
	t.Helper()
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeText(t, filepath.Join(dir, "base.txt"), "base\n")
	writeText(t, filepath.Join(dir, ".gitignore"), "*.log\n")
	isolationGit(t, dir, "init", "-q", "-b", "main")
	isolationGit(t, dir, "add", ".")
	isolationGit(t, dir, "commit", "-qm", "base")
}

// graph writes a graph of loop Shell nodes, each running its script in an
// isolated worktree of source and accepted when made.txt exists.
func (cleanupFixture) graph(t *testing.T, source string, scripts map[string]string) string {
	t.Helper()
	var ids, nodes []string
	for _, id := range []string{"a", "b"} {
		if script, ok := scripts[id]; ok {
			ids = append(ids, id)
			node := shellIsolationNode(id, source, script)
			nodes = append(nodes, strings.ReplaceAll(node, "GATE_CWD", quote(source)))
		}
	}
	text := "schema_version: 0\nid: cleanup\nunits: [" + strings.Join(ids, ", ") + "]\ninputs: {}\nnodes:\n" + strings.Join(nodes, "") + "edges: []\noutputs: {}\n"
	path := filepath.Join(t.TempDir(), "graph.yaml")
	writeText(t, path, text)
	return path
}

func (f cleanupFixture) runArgs(graphPath string) []string {
	return []string{"run", graphPath, "--store-dir", f.store, "--worktree-root", f.root, "--retain-worktrees", "always", "--json"}
}

// run finishes a run of the scripts in source and returns its ID.
func (f cleanupFixture) run(t *testing.T, source string, scripts map[string]string) string {
	t.Helper()
	var out, errOut bytes.Buffer
	runCommand(context.Background(), f.runArgs(f.graph(t, source, scripts)), &out, &errOut)
	var doc struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil || doc.RunID == "" {
		t.Fatalf("%v in %s (stderr %s)", err, &out, &errOut)
	}
	return doc.RunID
}

// standard is a finished run with an accepted unit a and an exhausted unit b,
// both of whose worktrees are retained.
func (f cleanupFixture) standard(t *testing.T) string {
	t.Helper()
	return f.run(t, f.source, map[string]string{"a": "echo a >made.txt", "b": "echo b >other.txt"})
}

func (f cleanupFixture) args(extra ...string) []string {
	return append([]string{"runs", "worktrees", "--repo", f.source, "--store-dir", f.store}, extra...)
}

// report runs `runs worktrees --json` and returns the items and the exit code.
func (f cleanupFixture) report(t *testing.T, extra ...string) (cliWorktrees, int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := runCommand(context.Background(), f.args(append([]string{"--json"}, extra...)...), &out, &errOut)
	return decodeWorktrees(t, out.Bytes()), code
}

func decodeWorktrees(t *testing.T, data []byte) cliWorktrees {
	t.Helper()
	var doc struct {
		Worktrees *cliWorktrees `json:"worktrees"`
	}
	if err := json.Unmarshal(data, &doc); err != nil || doc.Worktrees == nil {
		t.Fatalf("%v in %s", err, data)
	}
	return *doc.Worktrees
}

func worktreeOf(t *testing.T, report cliWorktrees, node string) cliWorktreeItem {
	t.Helper()
	for _, item := range report.Items {
		if item.Kind == kindWorktree && item.NodeID == node {
			return item
		}
	}
	t.Fatalf("no worktree of node %s in %+v", node, report.Items)
	return cliWorktreeItem{}
}

func refEnding(t *testing.T, report cliWorktrees, part string) cliWorktreeItem {
	t.Helper()
	for _, item := range report.Items {
		if item.Kind == kindRef && strings.Contains(item.Ref, part) {
			return item
		}
	}
	t.Fatalf("no ref with %q in %+v", part, report.Items)
	return cliWorktreeItem{}
}

func wantItem(t *testing.T, item cliWorktreeItem, state cleanup.State, reason cleanup.Reason) {
	t.Helper()
	if item.State != state || item.Reason != reason {
		t.Errorf("%s %s%s: %s/%s (%s), want %s/%s", item.Kind, item.Path, item.Ref, item.State, item.Reason, item.Detail, state, reason)
	}
}

func mustExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); err != nil {
		t.Errorf("%s: %v", path, err)
	}
}

func mustBeGone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("%s is still there (%v)", path, err)
	}
}

// repositoryState is what a command that only lists must leave as it is.
func repositoryState(t *testing.T, source string) string {
	t.Helper()
	return isolationGit(t, source, "for-each-ref") + "\n" + isolationGit(t, source, "worktree", "list", "--porcelain") + "\n" +
		isolationGit(t, source, "status", "--porcelain", "--ignored") + "\n" + isolationGit(t, source, "count-objects", "-v")
}

// roadmap: F3.1-AC3
func TestWorktreesListsWithoutChangingAnything(t *testing.T) {
	f := newCleanupFixture(t)
	runID := f.standard(t)
	before := repositoryState(t, f.source)
	report, code := f.report(t)
	if code != exitOK {
		t.Fatalf("exit %d", code)
	}
	a, b := worktreeOf(t, report, "a"), worktreeOf(t, report, "b")
	wantItem(t, a, cleanup.Removable, cleanup.Integrated)
	wantItem(t, b, cleanup.Unintegrated, cleanup.Uncommitted)
	wantItem(t, refEnding(t, report, "/integrated"), cleanup.Unintegrated, cleanup.NotContained)
	wantItem(t, refEnding(t, report, "/units/a-"), cleanup.Unintegrated, cleanup.NotContained)
	if a.RunID != runID || a.RunState != cleanup.RunStateFinished || a.RunStatus == "" || a.Commit == "" {
		t.Errorf("item %+v", a)
	}
	var text, errOut bytes.Buffer
	if code := runCommand(context.Background(), f.args(), &text, &errOut); code != exitOK {
		t.Fatalf("exit %d %s", code, &errOut)
	}
	for _, want := range []string{quote(a.Path), "removable    worktree", "Nothing was removed: 1 removable, 3 unintegrated."} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("text lacks %q:\n%s", want, &text)
		}
	}
	mustExist(t, a.Path)
	mustExist(t, b.Path)
	if after := repositoryState(t, f.source); after != before {
		t.Errorf("listing changed the repository:\n%s\n---\n%s", before, after)
	}
}

// roadmap: F3.1-AC3
func TestWorktreesOfARepositoryWithoutRunsAndUsage(t *testing.T) {
	f := newCleanupFixture(t)
	report, code := f.report(t)
	if code != exitOK || report.Items == nil || len(report.Items) != 0 {
		t.Fatalf("exit %d %+v", code, report)
	}
	var out, errOut bytes.Buffer
	if code := runCommand(context.Background(), f.args("--include-unintegrated"), &out, &errOut); code != exitUsage || !strings.Contains(errOut.String(), "needs --remove") {
		t.Errorf("exit %d %s", code, &errOut)
	}
	errOut.Reset()
	if code := runCommand(context.Background(), []string{"runs", "worktrees", "--repo", t.TempDir()}, &out, &errOut); code != exitRun || !strings.Contains(errOut.String(), "not a usable Git repository") {
		t.Errorf("exit %d %s", code, &errOut)
	}
}

// roadmap: F3.1-AC8
func TestWorktreesIsNotOfferedOnWindows(t *testing.T) {
	var out, errOut bytes.Buffer
	code := worktreesCommand(context.Background(), windowsGOOS, []string{"--remove"}, &out, &errOut)
	if code != exitUsage || !strings.Contains(errOut.String(), "Linux and macOS only") || out.Len() != 0 {
		t.Fatalf("exit %d %q %q", code, &out, &errOut)
	}
}

// roadmap: F3.1-AC4, F3.1-AC5
func TestWorktreesRemovesOnlyWhatIsHeldElsewhere(t *testing.T) {
	t.Parallel()
	f := newCleanupFixture(t)
	f.standard(t)
	listed, _ := f.report(t)
	a, b := worktreeOf(t, listed, "a"), worktreeOf(t, listed, "b")
	head := isolationGit(t, f.source, "rev-parse", "HEAD")

	report, code := f.report(t, "--remove")
	if code != exitOK {
		t.Fatalf("exit %d %+v", code, report.Items)
	}
	wantItem(t, worktreeOf(t, report, "a"), cleanup.Removed, cleanup.Integrated)
	wantItem(t, worktreeOf(t, report, "b"), cleanup.Unintegrated, cleanup.Uncommitted)
	wantItem(t, refEnding(t, report, "/integrated"), cleanup.Unintegrated, cleanup.NotContained)
	mustBeGone(t, a.Path)
	mustExist(t, filepath.Join(b.Path, "other.txt"))

	// The result is merged: the refs hold nothing of their own any more.
	integrated := refEnding(t, report, "/integrated")
	isolationGit(t, f.source, "branch", "keep", integrated.Commit)
	report, code = f.report(t, "--remove")
	if code != exitOK {
		t.Fatalf("exit %d %+v", code, report.Items)
	}
	wantItem(t, refEnding(t, report, "/integrated"), cleanup.Removed, cleanup.Contained)
	wantItem(t, refEnding(t, report, "/units/a-"), cleanup.Removed, cleanup.Contained)
	if left := isolationGit(t, f.source, "for-each-ref", "refs/tarmind"); left != "" {
		t.Errorf("refs left: %s", left)
	}
	if got := isolationGit(t, f.source, "rev-parse", "keep", "HEAD"); got != integrated.Commit+"\n"+head {
		t.Errorf("a branch moved: %s", got)
	}
	mustExist(t, b.Path)
}

// roadmap: F3.1-AC5
func TestWorktreesKeepsEveryKindOfContentUntilAsked(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		change func(t *testing.T, path string)
		reason cleanup.Reason
	}{
		"modified":  {func(t *testing.T, path string) { writeText(t, filepath.Join(path, "base.txt"), "changed\n") }, cleanup.Uncommitted},
		"untracked": {func(t *testing.T, path string) { writeText(t, filepath.Join(path, "new.txt"), "new\n") }, cleanup.Uncommitted},
		"ignored":   {func(t *testing.T, path string) { writeText(t, filepath.Join(path, "run.log"), "log\n") }, cleanup.Uncommitted},
		"deleted": {func(t *testing.T, path string) {
			if err := os.Remove(filepath.Join(path, "base.txt")); err != nil {
				t.Fatal(err)
			}
		}, cleanup.Uncommitted},
		"index only": {func(t *testing.T, path string) {
			writeText(t, filepath.Join(path, "base.txt"), "staged\n")
			isolationGit(t, path, "add", "base.txt")
			writeText(t, filepath.Join(path, "base.txt"), "base\n")
		}, cleanup.Uncommitted},
		"assumed unchanged": {func(t *testing.T, path string) {
			isolationGit(t, path, "update-index", "--assume-unchanged", "base.txt")
			writeText(t, filepath.Join(path, "base.txt"), "hidden\n")
		}, cleanup.Uncommitted},
		"commit that only ORIG_HEAD names": {func(t *testing.T, path string) {
			metadata := isolationGit(t, path, "rev-parse", "--absolute-git-dir")
			commit := isolationGit(t, path, "commit-tree", "-m", "aside", "HEAD^{tree}")
			writeText(t, filepath.Join(metadata, "ORIG_HEAD"), commit+"\n")
		}, cleanup.UnreferencedCommits},
		"commit only in the reflog": {func(t *testing.T, path string) {
			head := isolationGit(t, path, "rev-parse", "HEAD")
			tree := isolationGit(t, path, "write-tree")
			isolationGit(t, path, "commit", "-qm", "local")
			isolationGit(t, path, "reset", "-q", "--soft", head)
			isolationGit(t, path, "read-tree", tree)
			metadata := isolationGit(t, path, "rev-parse", "--absolute-git-dir")
			if err := os.Remove(filepath.Join(metadata, "ORIG_HEAD")); err != nil {
				t.Fatal(err)
			}
		}, cleanup.UnreferencedCommits},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newCleanupFixture(t)
			f.standard(t)
			listed, _ := f.report(t)
			path := worktreeOf(t, listed, "a").Path
			tc.change(t, path)

			report, code := f.report(t, "--remove")
			if code != exitOK {
				t.Fatalf("exit %d %+v", code, report.Items)
			}
			wantItem(t, worktreeOf(t, report, "a"), cleanup.Unintegrated, tc.reason)
			mustExist(t, path)

			report, code = f.report(t, "--remove", "--include-unintegrated")
			if code != exitOK {
				t.Fatalf("exit %d %+v", code, report.Items)
			}
			wantItem(t, worktreeOf(t, report, "a"), cleanup.Removed, tc.reason)
			mustBeGone(t, path)
		})
	}
}

// roadmap: F3.1-AC4
func TestWorktreesKeepsWhatItCannotAttribute(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		breakRun func(t *testing.T, f cleanupFixture, runID string)
		reason   cleanup.Reason
	}{
		"pruned from the store": {func(t *testing.T, f cleanupFixture, runID string) {
			if err := os.RemoveAll(filepath.Join(f.store, runID)); err != nil {
				t.Fatal(err)
			}
		}, cleanup.RunUnknown},
		"corrupt log": {func(t *testing.T, f cleanupFixture, runID string) {
			writeText(t, filepath.Join(f.store, runID, "events.jsonl"), "not an event\n")
		}, cleanup.RunUnreadable},
		"newer schema": {func(t *testing.T, f cleanupFixture, runID string) {
			writeText(t, filepath.Join(f.store, runID, "events.jsonl"), `{"schema_version":999,"run_id":"`+runID+`","sequence":1}`+"\n")
		}, cleanup.RunUnreadable},
		"lock held": {func(t *testing.T, f cleanupFixture, runID string) {
			release, err := store.Store{Dir: f.store}.LockRun(runID)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = release() })
		}, cleanup.RunRunning},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newCleanupFixture(t)
			runID := f.standard(t)
			listed, _ := f.report(t)
			path := worktreeOf(t, listed, "a").Path
			tc.breakRun(t, f, runID)
			before := repositoryState(t, f.source)

			report, code := f.report(t, "--remove", "--include-unintegrated")
			if code != exitOK {
				t.Fatalf("exit %d %+v", code, report.Items)
			}
			ref := refEnding(t, report, "/integrated")
			wantItem(t, ref, cleanup.Kept, tc.reason)
			for _, item := range report.Items {
				// A run whose log cannot be read has no known directory names.
				if item.State != cleanup.Kept {
					t.Errorf("item %+v", item)
				}
			}
			mustExist(t, path)
			if after := repositoryState(t, f.source); after != before {
				t.Errorf("the repository changed:\n%s\n---\n%s", before, after)
			}
		})
	}
}

// roadmap: F3.1-AC4
func TestWorktreesKeepsARunWhoseProcessMayBeAlive(t *testing.T) {
	f := newCleanupFixture(t)
	runID := f.standard(t)
	writeRecord(t, f.store, runID, orphanLines("boot-now")...)
	cleaner := newWorktreeCleaner(store.Store{Dir: f.store}, f.source)
	cleaner.reporter = scriptedReporter(f.store, "linux")
	var out, errOut bytes.Buffer
	request := worktreesRequest{repo: f.source, jsonMode: true, remove: true, includeUnintegrated: true}
	if code := runWorktrees(context.Background(), cleaner, request, &out, &errOut); code != exitOK {
		t.Fatalf("exit %d %s", code, &errOut)
	}
	report := decodeWorktrees(t, out.Bytes())
	for _, item := range report.Items {
		wantItem(t, item, cleanup.Kept, cleanup.Processes)
	}
	mustExist(t, worktreeOf(t, report, "a").Path)
}

// roadmap: F3.1-AC4
func TestWorktreesOfTwoRepositoriesShareAStore(t *testing.T) {
	t.Parallel()
	f := newCleanupFixture(t)
	other := f
	other.source = filepath.Join(filepath.Dir(f.source), "other")
	f.initRepository(t, other.source)
	f.standard(t)
	f.run(t, other.source, map[string]string{"a": "echo a >made.txt"})
	before := repositoryState(t, other.source)

	report, code := f.report(t, "--remove", "--include-unintegrated")
	if code != exitOK || len(report.Items) != 4 {
		t.Fatalf("exit %d %+v", code, report.Items)
	}
	if after := repositoryState(t, other.source); after != before {
		t.Errorf("the other repository changed:\n%s\n---\n%s", before, after)
	}
	listed, _ := other.report(t)
	wantItem(t, worktreeOf(t, listed, "a"), cleanup.Removable, cleanup.Integrated)

	// The same refs in a copy of the repository belong to the run of the original.
	isolationGit(t, f.source, "fetch", "-q", other.source, "refs/tarmind/*:refs/tarmind/*")
	report, _ = f.report(t, "--remove", "--include-unintegrated")
	wantItem(t, refEnding(t, report, "/integrated"), cleanup.Kept, cleanup.OtherRepository)
}
