package cliproc

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUserHomeSkipsOnlyItsEntriesAtTheHomeDirectory(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := NewUserHome(home, ".tool/mcp.json")
	if !h.SkipsAncestorEntry(home, ".tool/mcp.json") {
		t.Error("the user-level entry at the home directory must be skipped")
	}
	if h.SkipsAncestorEntry(home, ".tool/project.json") {
		t.Error("an entry that is not user-level must not be skipped at the home directory")
	}
	if h.SkipsAncestorEntry(filepath.Dir(home), ".tool/mcp.json") {
		t.Error("a directory other than the home directory must not be skipped")
	}
}

func TestUserHomeWithoutAUsableDirectorySkipsNothing(t *testing.T) {
	for _, dir := range []string{"", "relative/home", filepath.Join(t.TempDir(), "missing")} {
		if NewUserHome(dir, ".tool/mcp.json").SkipsAncestorEntry(dir, ".tool/mcp.json") {
			t.Errorf("home %q must skip nothing", dir)
		}
	}
}

func TestUserHomeResolvesASymlinkedHome(t *testing.T) {
	real, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "home-link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if !NewUserHome(link, ".tool/mcp.json").SkipsAncestorEntry(real, ".tool/mcp.json") {
		t.Error("a home given through a symlink must match its canonical ancestor")
	}
}
