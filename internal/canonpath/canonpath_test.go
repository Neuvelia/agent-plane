package canonpath

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func mustResolve(t *testing.T, path string) string {
	t.Helper()
	resolved, err := Resolve(path)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func TestResolveFollowsASymbolicLinkInTheMiddleOfAPath(t *testing.T) {
	dir := mustResolve(t, t.TempDir())
	target := filepath.Join(dir, "target")
	if err := os.MkdirAll(filepath.Join(target, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create a symbolic link: %v", err)
	}
	if got := mustResolve(t, filepath.Join(link, "sub")); got != filepath.Join(target, "sub") {
		t.Fatalf("Resolve = %q", got)
	}
	info, err := os.Lstat(link)
	if err != nil || !IsLink(info.Mode()) {
		t.Fatalf("a symbolic link is not a link: %v %v", info, err)
	}
	if info, err = os.Lstat(target); err != nil || IsLink(info.Mode()) {
		t.Fatalf("a directory is a link: %v %v", info, err)
	}
}

func TestResolveIsIdempotentAndLocal(t *testing.T) {
	once := mustResolve(t, t.TempDir())
	if twice := mustResolve(t, once); twice != once {
		t.Fatalf("%q resolves to %q", once, twice)
	}
	if IsNetwork(once) {
		t.Fatalf("%q is on a network share", once)
	}
}

func TestResolveReportsAMissingPath(t *testing.T) {
	if got, err := Resolve(filepath.Join(t.TempDir(), "none")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Resolve = %q, %v", got, err)
	}
}
