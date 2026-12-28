package worktree

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// blob returns the exact content of name in commit; gitIn trims it.
func blob(t *testing.T, dir, commit, name string) string {
	t.Helper()
	result, err := gitstate.Run(context.Background(), dir, gitstate.RunOptions{}, "cat-file", "blob", commit+":"+name)
	if err != nil {
		t.Fatal(err)
	}
	return string(result.Stdout)
}

func TestSnapshotConvertsLineEndingsAsTheUsersGitDoes(t *testing.T) {
	for _, tc := range []struct{ autoCRLF, checkedOut, written string }{
		{"true", "a\r\n", "x\ny\n"},
		{"input", "a\n", "x\ny\n"},
		{"false", "a\n", "x\r\ny\r\n"},
	} {
		t.Run(tc.autoCRLF, func(t *testing.T) {
			src := newSource(t)
			writeFile(t, filepath.Join(src, "crlf.txt"), "old\r\n")
			gitIn(t, src, "add", ".")
			gitIn(t, src, "commit", "-q", "-m", "crlf")
			root := filepath.Join(filepath.Dir(src), "wt")
			pre, err := Preflight(context.Background(), src, root)
			if err != nil {
				t.Fatal(err)
			}
			if pre.LineEndings, err = gitstate.NewLineEndings(tc.autoCRLF, ""); err != nil {
				t.Fatal(err)
			}
			mgr, err := NewManager(root)
			if err != nil {
				t.Fatal(err)
			}
			h, err := mgr.Create(context.Background(), pre, runID, nodeA)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(filepath.Join(h.Path(), "a.txt")); err != nil || string(got) != tc.checkedOut {
				t.Fatalf("checked out %q, %v; want %q", got, err, tc.checkedOut)
			}
			writeFile(t, filepath.Join(h.Path(), "new.txt"), "x\r\ny\r\n")
			writeFile(t, filepath.Join(h.Path(), "crlf.txt"), "new\r\n")
			ref, err := UnitRef(runID, "a")
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := mgr.Snapshot(context.Background(), h, ref)
			if err != nil {
				t.Fatal(err)
			}
			if snapshot.ChangedPaths != 2 {
				t.Errorf("%d changed paths; an untouched file must not count", snapshot.ChangedPaths)
			}
			if got := blob(t, src, snapshot.Commit, "new.txt"); got != tc.written {
				t.Errorf("new file %q, want %q", got, tc.written)
			}
			if got := blob(t, src, snapshot.Commit, "crlf.txt"); got != "new\r\n" {
				t.Errorf("a file committed with CRLF keeps it, got %q", got)
			}
		})
	}
}

// A CRLF checkout whose files were only touched is clean for the user's Git on
// Windows. Elsewhere user configuration is ignored, so it stays refused.
func TestPreflightReadsTheUsersLineEndingsOnWindowsOnly(t *testing.T) {
	src := newSource(t)
	config := filepath.Join(t.TempDir(), "config")
	writeFile(t, config, "[core]\n\tautocrlf = true\n")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	file := filepath.Join(src, "a.txt")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	gitIn(t, src, "-c", "core.autocrlf=true", "checkout", "--", "a.txt")
	if got, err := os.ReadFile(file); err != nil || string(got) != "a\r\n" {
		t.Fatalf("checked out %q, %v", got, err)
	}
	touched := time.Now().Add(-time.Hour)
	if err := os.Chtimes(file, touched, touched); err != nil {
		t.Fatal(err)
	}
	pre, err := Preflight(context.Background(), src, filepath.Join(filepath.Dir(src), "wt"))
	if runtime.GOOS != "windows" {
		wantCode(t, err, CodeDirtyTracked)
		return
	}
	want, _ := gitstate.NewLineEndings("true", "")
	if err != nil || pre.LineEndings != want {
		t.Fatalf("%+v, %v", pre, err)
	}
}
