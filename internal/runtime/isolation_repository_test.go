package runtime_test

import (
	"testing"

	"github.com/Neuvelia/tarmind/internal/canonpath"
)

// committedTestRepo is a committed repository: a.txt, a three-line b.txt and shared.txt.
func committedTestRepo(t *testing.T) string {
	t.Helper()
	dir, err := canonpath.Resolve(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isoGit(t, dir, "init", "-q")
	// The assertions compare exact LF bytes even where Git defaults to CRLF.
	isoGit(t, dir, "config", "--local", "core.autocrlf", "false")
	isoWrite(t, dir, "a.txt", "a\n")
	isoWrite(t, dir, "b.txt", "l1\nl2\nl3\n")
	isoWrite(t, dir, "shared.txt", "one\ntwo\nthree\n")
	isoGit(t, dir, "add", ".")
	isoGit(t, dir, "commit", "-q", "-m", "base")
	return dir
}

// Exercise the real Git fixture on every host, independently of whether
// the runtime can start an isolated producer there.
func TestIsolationGitFixtureCreatesACleanCommittedRepository(t *testing.T) {
	source := committedTestRepo(t)
	if status := isoGit(t, source, "status", "--porcelain"); status != "" {
		t.Fatalf("unexpected changes after commit: %s", status)
	}
	if got := isoGit(t, source, "show", "HEAD:shared.txt"); got != "one\ntwo\nthree" {
		t.Fatalf("committed shared.txt = %q", got)
	}
	if got := isoRead(t, source, "shared.txt"); got != "one\ntwo\nthree\n" {
		t.Fatalf("checked out shared.txt = %q", got)
	}
}
