//go:build linux || darwin

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/Neuvelia/tarmind/internal/app/cleanup"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// F1.4c with ADR-0095: the temporary worktree of a golden proof that a killed
// runner left.

// killDuringGoldenProof kills a runner while the check of a golden proof runs
// and returns the run ID and the arguments that started it. The check is green
// with the patch from the second proof on.
func killDuringGoldenProof(t *testing.T, f cleanupFixture, isolated bool) (runID string, args []string) {
	t.Helper()
	dir := t.TempDir()
	ready, hold, marker := filepath.Join(dir, "ready"), filepath.Join(dir, "hold"), filepath.Join(dir, "marker")
	must(t, syscall.Mkfifo(ready, 0o600), syscall.Mkfifo(hold, 0o600))
	patch := filepath.Join(dir, "golden.diff")
	writeText(t, patch, goldenDone)
	check := fmt.Sprintf("test -f done || exit 1; test -f %[1]s && exit 0; : >%[1]s; echo go >%[2]s; cat %[3]s", marker, ready, hold)
	graph := baselineGraph(t, f.source, check)
	text, err := os.ReadFile(graph)
	must(t, err)
	text = bytes.Replace(text, []byte("{require: red}"), fmt.Appendf(nil, "{require: red, golden_patch: %q}", patch), 1)
	if isolated {
		text = bytes.Replace(text, []byte("config: {command: /bin/sh,"), []byte("config: {isolation: worktree, command: /bin/sh,"), 1)
		text = append([]byte("units: [fix]\n"), text...)
	}
	must(t, os.WriteFile(graph, text, 0o600))
	args = []string{"run", graph, "--resumable", "--input", "task=fix", "--store-dir", f.store, "--worktree-root", f.root, "--json"}
	child := startCrashChild(t, "TestCrashHelperProcess", "cli", true, args...)
	openFIFO(t, ready, os.O_RDONLY)
	openFIFO(t, hold, os.O_WRONLY) // closing it at the end lets the check end
	child.kill()
	entries, err := os.ReadDir(f.store)
	must(t, err)
	for _, entry := range entries {
		if entry.IsDir() {
			return entry.Name(), args
		}
	}
	t.Fatal("no run in the store")
	return "", nil
}

func goldenItem(t *testing.T, report cliWorktrees) cliWorktreeItem {
	t.Helper()
	for _, item := range report.Items {
		if item.Kind == kindWorktree && strings.HasSuffix(item.Path, run.GoldenNodeRunSuffix) {
			return item
		}
	}
	t.Fatalf("no worktree of a golden proof in %+v", report.Items)
	return cliWorktreeItem{}
}

func resumeLeftover(t *testing.T, f cleanupFixture, runID string) {
	t.Helper()
	var out, errOut bytes.Buffer
	// The check of the killed runner still runs; resume refuses until it is gone.
	if code := runCommand(context.Background(), []string{"runs", "orphans", runID, "--terminate", "--store-dir", f.store}, &out, &errOut); code != exitOK {
		t.Fatalf("orphans exit %d: %s %s", code, &out, &errOut)
	}
	out.Reset()
	code := runCommand(context.Background(), []string{"runs", "resume", runID, "--store-dir", f.store, "--retry", "fix", "--json"}, &out, &errOut)
	if code != exitOK {
		t.Fatalf("resume exit %d: %s %s", code, &out, &errOut)
	}
}

// roadmap: F3.1-AC4, F3.1-AC5
func TestWorktreesRemovesALeftoverGoldenWorktreeOnlyWhenAsked(t *testing.T) {
	t.Parallel()
	f := newCleanupFixture(t)
	runID, _ := killDuringGoldenProof(t, f, true)
	listed, _ := f.report(t)
	left := goldenItem(t, listed)
	wantItem(t, left, cleanup.Kept, cleanup.RunInterrupted)
	if left.RunID != runID || left.NodeID != "fix" {
		t.Errorf("item %+v", left)
	}
	resumeLeftover(t, f, runID)

	report, code := f.report(t, "--remove")
	if code != exitOK {
		t.Fatalf("exit %d %+v", code, report.Items)
	}
	wantItem(t, goldenItem(t, report), cleanup.Unintegrated, cleanup.Uncommitted)
	mustExist(t, filepath.Join(left.Path, "done"))

	report = f.removeEverything(t)
	wantItem(t, goldenItem(t, report), cleanup.Removed, cleanup.Uncommitted)
	mustBeGone(t, left.Path)
}

// Without a recorded source repository the name alone removes nothing.
//
// roadmap: F3.1-AC4
func TestWorktreesKeepsALeftoverGoldenWorktreeThatItsRunCannotProve(t *testing.T) {
	f := newCleanupFixture(t)
	runID, _ := killDuringGoldenProof(t, f, false)
	resumeLeftover(t, f, runID)
	report := f.removeEverything(t)
	left := goldenItem(t, report)
	wantItem(t, left, cleanup.Kept, cleanup.NotProven)
	if left.RunID != runID || left.NodeID != "fix" || !strings.Contains(left.Detail, "git worktree remove --force") {
		t.Errorf("item %+v", left)
	}
	mustExist(t, filepath.Join(left.Path, "done"))
}

// A run in which only golden proofs made worktrees has no base commit to name.
func TestJSONOmitsTheBaseCommitThatARunDoesNotHave(t *testing.T) {
	only, err := json.Marshal(isolationForJSON(&run.IsolationResult{Retained: []run.RetainedWorkspace{{NodeID: "fix", Path: "/w", Reason: "cleanup_error"}}}))
	must(t, err)
	isolated, err := json.Marshal(isolationForJSON(&run.IsolationResult{BaseSHA: "abc"}))
	must(t, err)
	if strings.Contains(string(only), "base_sha") || !strings.Contains(string(isolated), `"base_sha":"abc"`) {
		t.Fatalf("%s\n%s", only, isolated)
	}
}
