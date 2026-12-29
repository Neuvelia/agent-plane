//go:build darwin || linux

package worktree

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/gitlocate"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// wrappedGit puts a git on PATH that runs before, a shell snippet that may use
// "$real", ahead of every command whose arguments match pattern.
func wrappedGit(t *testing.T, pattern, before string) {
	t.Helper()
	testenv.RequireExecutable(t, "/bin/sh")
	real, err := gitlocate.ResolveGit()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := "#!/bin/sh\nreal='" + real + "'\ncase \"$*\" in " + pattern + ") " + before + " ;; esac\nexec \"$real\" \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestCreateNamesAWorktreeItCouldNotRemove(t *testing.T) {
	f := newFixture(t)
	wrappedGit(t, `*"reset --quiet"*|*"worktree remove"*`, "exit 1")
	_, err := f.mgr.Create(context.Background(), f.pre, "run", "node")
	failed := wantCode(t, err, CodeCreate)
	path := filepath.Join(f.root, directoryName("run", "node"))
	if !strings.Contains(failed.Message, strconv.Quote(path)) {
		t.Fatalf("the path is not named: %s", failed.Message)
	}
}

func TestRunRefsAreWrittenWithoutDereferencing(t *testing.T) {
	f := newFixture(t)
	log := loggedGit(t)
	lifeCycle(t, f, nil)
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	updates := 0
	for _, line := range strings.Split(string(data), "\n") {
		if strings.Contains(line, " update-ref ") {
			updates++
			if !strings.Contains(line, " update-ref --no-deref ") {
				t.Fatalf("a ref was written through symbolic refs: %s", line)
			}
		}
	}
	if updates != 2 {
		t.Fatalf("%d ref updates, want the unit ref and the integration ref", updates)
	}
}

// A ref that moves after it was read is not overwritten.
func TestIntegrateDoesNotOverwriteARefThatMovedMeanwhile(t *testing.T) {
	f := newFixture(t)
	first, second := twoUnits(t, f)
	merged, err := f.mgr.Integrate(context.Background(), f.pre, tipRef(t), "", Unit{Commit: first})
	if err != nil {
		t.Fatal(err)
	}
	wrappedGit(t, `*merge-tree*`, `"$real" update-ref `+tipRef(t)+" "+f.pre.BaseSHA)
	_, err = f.mgr.Integrate(context.Background(), f.pre, tipRef(t), merged.TipCommit, Unit{Commit: second})
	wantCode(t, err, CodeIntegrate)
	if got := gitIn(t, f.src, "rev-parse", tipRef(t)); got != f.pre.BaseSHA {
		t.Fatalf("the ref was overwritten with %s", got)
	}
}
