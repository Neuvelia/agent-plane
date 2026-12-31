//go:build linux || darwin

package gitstate_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// roadmap: F3.8-AC11
func TestUncommittedListsWhatHeadDoesNotHold(t *testing.T) {
	root, _ := leftoverRepo(t)
	write := func(name, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(root, filepath.Dir(name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"clean", "edited", "staged", "gone", "locked"} {
		write(name, name+"\n")
	}
	write(".gitignore", "*.env\nbuild/\n")
	leftoverGitRun(t, root, "add", "-A")
	leftoverGitRun(t, root, "commit", "-qm", "files")
	write("edited", "other\n")
	write("staged", "other\n")
	leftoverGitRun(t, root, "add", "staged")
	write("staged", "staged\n") // only the index differs
	write("new", "new\n")
	write("local.env", "x\n")
	write("build/out/deep", "x\n")
	if err := os.Remove(filepath.Join(root, "gone")); err != nil {
		t.Fatal(err)
	}
	// Neither can be compared or read; both are listed for the reader to refuse.
	if err := os.Chmod(filepath.Join(root, "locked"), 0); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(root, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	files, err := gitstate.Uncommitted(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"edited", "new", "staged"}
	if os.Geteuid() != 0 {
		want = []string{"edited", "locked", "new", "staged"}
	}
	got := slices.DeleteFunc(slices.Clone(files.Paths), func(p string) bool { return p == "pipe" })
	if !slices.Equal(got, want) {
		t.Fatalf("paths %v, want %v", files.Paths, want)
	}
	if !slices.Equal(files.Ignored, []string{"build/out/deep", "local.env"}) {
		t.Fatalf("ignored %v", files.Ignored)
	}
}

// roadmap: F3.8-AC11
func TestUncommittedNeedsAWorkTreeRoot(t *testing.T) {
	root, _ := leftoverRepo(t)
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{sub, t.TempDir()} {
		if _, err := gitstate.Uncommitted(context.Background(), dir); err == nil {
			t.Fatalf("%s: want an error", dir)
		}
	}
}
