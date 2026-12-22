package hostprobe

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRootsResolvesLinksOfTheExistingPrefix(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(base, "outside")
	workspace := filepath.Join(base, "workspace")
	for _, dir := range []string{outside, workspace} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(workspace, "out")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join(base, "missing"), filepath.Join(workspace, "dangling")); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		filepath.Join(workspace, "out", "new", "dir"): filepath.Join(outside, "new", "dir"),
		filepath.Join(workspace, "fresh", "dir"):      filepath.Join(workspace, "fresh", "dir"),
		workspace:                                     workspace,
	} {
		got, err := Roots{}.Resolve(path)
		if err != nil || got != want {
			t.Errorf("Resolve(%q) = %q, %v; want %q", path, got, err, want)
		}
	}
	if got, err := (Roots{}).Resolve(filepath.Join(workspace, "dangling", "x")); err == nil {
		t.Errorf("a dangling link resolved to %q", got)
	}
}

func TestRootsResolvesRelativeAndEmptyPathsFromTheWorkingDirectory(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", "."} {
		if got, err := (Roots{}).Resolve(path); err != nil || got != want {
			t.Errorf("Resolve(%q) = %q, %v; want %q", path, got, err, want)
		}
	}
}
