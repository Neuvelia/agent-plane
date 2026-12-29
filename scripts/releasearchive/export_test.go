package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// smallModule is a committed checkout with just enough to make a release.
func smallModule(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	stamper, err := os.ReadFile(filepath.Join(repoRoot, "scripts", "versionstamp", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	writeFiles(t, dir, map[string]string{
		"scripts/versionstamp/main.go": string(stamper),
		"go.mod":                       "module github.com/Neuvelia/tarmind\n\ngo 1.26\n",
		"cmd/tarmind/main.go":          "package main\n\nfunc main() {}\n",
		"LICENSE":                      "committed license\n",
		"NOTICE":                       "notice\n",
		"THIRD_PARTY_NOTICES":          "others\n",
	})
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "first")
	return dir
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// The date of scripts/versionstamp, SOURCE_DATE_EPOCH when it is set, is also
// the time of the files in the archives.
// roadmap: REL1-AC12
func TestSourceDateEpochDatesTheRelease(t *testing.T) {
	t.Setenv("SOURCE_DATE_EPOCH", "1700000000")
	root := smallModule(t)
	src, err := readSource(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := stamp(context.Background(), src, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if !got.time.Equal(time.Unix(1700000000, 0)) {
		t.Fatalf("time = %v", got.time)
	}
	for _, part := range []string{"version.current=1.2.3", "version.commit=" + src.commit + " ", "version.date=2023-11-14T22:13:20Z"} {
		if !strings.Contains(got.ldflags, part) {
			t.Errorf("%q is not in %q", part, got.ldflags)
		}
	}
}

// Files that `git status` does not show are not part of the commit and must not
// be part of the release.
// roadmap: REL1-AC12
func TestOnlyTheCommitIsReleased(t *testing.T) {
	root := smallModule(t)
	writeFiles(t, root, map[string]string{
		".git/info/exclude":       "cmd/tarmind/zz_local.go\n",
		"cmd/tarmind/zz_local.go": "this does not compile\n",
	})
	gitIn(t, root, "update-index", "--skip-worktree", "LICENSE")
	writeFiles(t, root, map[string]string{"LICENSE": "local license\n"})
	out := filepath.Join(t.TempDir(), "dist")
	if err := run(context.Background(), []string{"-version", "v1.2.3", "-root", root, "-out", out}, io.Discard); err != nil {
		t.Fatal(err)
	}
	members := readArchive(t, filepath.Join(out, "tarmind_1.2.3_linux_amd64.tar.gz"))
	if got := members[0].data; !bytes.Equal(got, []byte("committed license\n")) {
		t.Fatalf("LICENSE in the archive = %q", got)
	}
}

// A request to stop cancels the build, which removes its temporary files.
// roadmap: REL1-AC13
func TestSIGTERMCancelsTheBuild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no SIGTERM to send")
	}
	ctx, stop := stopContext()
	defer stop()
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if err := self.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("not cancelled")
	}
}
