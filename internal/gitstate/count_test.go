//go:build darwin || linux

package gitstate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func countReason(t *testing.T, err error) CountReason {
	t.Helper()
	var ce *CountError
	if !errors.As(err, &ce) {
		t.Fatalf("want *CountError, got %v", err)
	}
	return ce.Reason
}

func TestCountWorkingTreeCleanRepositoryIsZeroZero(t *testing.T) {
	got, err := CountWorkingTree(context.Background(), repo(t))
	if err != nil || got != (WorkingTreeCount{}) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

// roadmap: F2.5e-AC1
func TestCountWorkingTreeCountsModifiedAndUntrackedNotIgnored(t *testing.T) {
	dir := repo(t)
	write(t, dir, "a.txt", "changed")    // modified, unstaged
	write(t, dir, "dir/b.txt", "staged") // modified, staged
	runGit(t, dir, "add", "dir/b.txt")   //
	write(t, dir, "new1.txt", "x")       // untracked
	write(t, dir, "sub/new2.txt", "x")   // untracked in a new directory
	write(t, dir, "ignored.log", "x")    // ignored: not counted
	got, err := CountWorkingTree(context.Background(), dir)
	if err != nil || got != (WorkingTreeCount{Modified: 2, Untracked: 2}) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestCountWorkingTreeCountsADeletionAndARenameAsChangedPaths(t *testing.T) {
	dir := repo(t)
	if err := os.Remove(filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "mv", "dir/b.txt", "dir/c.txt")
	got, err := CountWorkingTree(context.Background(), dir)
	if err != nil || got.Modified != 3 || got.Untracked != 0 {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestCountWorkingTreeWorksBeforeTheFirstCommit(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init", "-q")
	write(t, dir, "x.txt", "x")
	got, err := CountWorkingTree(context.Background(), dir)
	if err != nil || got != (WorkingTreeCount{Untracked: 1}) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

// roadmap: F2.5e-AC1
func TestCountWorkingTreeUnknownReasons(t *testing.T) {
	repoDir := repo(t)
	notRepo := t.TempDir()
	cases := []struct {
		name, path string
		want       CountReason
	}{
		{"relative", "relative/dir", CountInvalid},
		{"missing", filepath.Join(notRepo, "nope"), CountMissing},
		{"not a repository", notRepo, CountNotRepository},
		{"subdirectory of a repository", filepath.Join(repoDir, "dir"), CountNotRepository},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := CountWorkingTree(context.Background(), c.path)
			if got := countReason(t, err); got != c.want {
				t.Fatalf("reason %q, want %q", got, c.want)
			}
		})
	}
}

// roadmap: F2.5e-AC1
func TestCountWorkingTreeMapsGitFailuresWithoutLeakingText(t *testing.T) {
	dir := repo(t)
	script := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncase \"$*\" in *status*) echo SECRET-STDERR-TEXT >&2; exit 3;; esac\nexec /usr/bin/git \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	previous := resolveGit
	resolveGit = func() (string, error) { return script, nil }
	t.Cleanup(func() { resolveGit = previous })
	_, err := CountWorkingTree(context.Background(), dir)
	if got := countReason(t, err); got != CountFailed {
		t.Fatalf("a failing status is git_failed, got %q", got)
	}
	if msg := err.Error(); msg != "git working tree count: git_failed" {
		t.Fatalf("error text %q", msg)
	}
	resolveGit = func() (string, error) { return "", errors.New("no git") }
	if _, err = CountWorkingTree(context.Background(), dir); countReason(t, err) != CountGitUnavailable {
		t.Fatalf("want git_unavailable, got %v", err)
	}
}

// roadmap: F2.5e-AC1
func TestCountWorkingTreeReportsTooLargeWhenStatusExceedsTheOutputBound(t *testing.T) {
	dir := repo(t)
	script := filepath.Join(t.TempDir(), "git")
	body := "#!/bin/sh\ncase \"$*\" in *status*) head -c 5000000 /dev/zero; exit 0;; esac\nexec /usr/bin/git \"$@\"\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	previous := resolveGit
	resolveGit = func() (string, error) { return script, nil }
	t.Cleanup(func() { resolveGit = previous })
	got, err := CountWorkingTree(context.Background(), dir)
	if reason := countReason(t, err); reason != CountTooLarge {
		t.Fatalf("reason %q, want too_large", reason)
	}
	if got != (WorkingTreeCount{}) {
		t.Fatalf("an unknown count must not carry numbers: %+v", got)
	}
}

func TestCountWorkingTreeStopsWhenTheCallerGivesUp(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := CountWorkingTree(ctx, repo(t))
	if got := countReason(t, err); got != CountTimeout {
		t.Fatalf("reason %q", got)
	}
}
