package gitstate

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func internalRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "out.go"), []byte("out"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "base"}} {
		if _, err := Run(context.Background(), dir, RunOptions{}, args...); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestLeftoverGitReadsNoPathAsAPattern(t *testing.T) {
	out, err := leftoverGit(context.Background(), internalRepo(t), "ls-files", "-z", "--", "*.go")
	if err != nil || len(out) != 0 {
		t.Fatalf("a pattern matched %q, err = %v", out, err)
	}
}

// ignoringCase is os.Lstat of a file system that ignores case.
func ignoringCase(full string) (fs.FileInfo, error) {
	folder, name := filepath.Split(full)
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if strings.EqualFold(entry.Name(), name) {
			return os.Lstat(filepath.Join(folder, entry.Name()))
		}
	}
	return nil, fs.ErrNotExist
}

// After a case-only rename is undone, both names are still recorded: the new
// one finds the restored file and must not count as a difference.
func TestLeftoversResolveACaseOnlyRename(t *testing.T) {
	dir := internalRepo(t)
	head, err := Run(context.Background(), dir, RunOptions{}, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	tree, err := readBaseline(context.Background(), dir, strings.TrimSpace(string(head.Stdout)))
	if err != nil {
		t.Fatal(err)
	}
	tree.lstatFile = ignoringCase
	observed, err := tree.observe(context.Background(), []string{"OUT.go", "out.go"})
	if err != nil || len(observed.differing) != 0 {
		t.Fatalf("differing = %v, err = %v", observed.differing, err)
	}
	if err := os.Rename(filepath.Join(dir, "out.go"), filepath.Join(dir, "OUT.go")); err != nil {
		t.Fatal(err)
	}
	observed, err = tree.observe(context.Background(), []string{"OUT.go"})
	if err != nil || len(observed.differing) != 1 || observed.differing[0] != "OUT.go" {
		t.Fatalf("a renamed file = %v, err = %v", observed.differing, err)
	}
}
