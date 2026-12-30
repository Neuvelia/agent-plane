package worktree

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// A recorded base can have links even when the current index and HEAD do
// not. Build one without asking the host to create a symbolic link.
func linkedBase(t *testing.T, source string) string {
	t.Helper()
	blob := gitIn(t, source, "rev-parse", "HEAD:a.txt")
	gitIn(t, source, "update-index", "--add", "--cacheinfo", "120000,"+blob+",nested/link")
	tree := gitIn(t, source, "write-tree")
	gitIn(t, source, "reset", "--mixed", "HEAD")
	return gitIn(t, source, "commit-tree", tree, "-m", "link")
}

func TestWindowsSymlinkConfigUsesControlledGitAndBaseModes(t *testing.T) {
	source := newSource(t)
	base := linkedBase(t, source)
	config := filepath.Join(t.TempDir(), "config")
	writeFile(t, config, "[core]\n\tsymlinks = false\n")
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	gitIn(t, source, "config", "core.symlinks", "false")
	if _, err := checkWindowsSymlinks(t.Context(), source, gitIn(t, source, "rev-parse", "HEAD")); err != nil {
		t.Fatal(err)
	}
	_, err := checkWindowsSymlinks(t.Context(), source, base)
	wantCode(t, err, CodeSymlinksUnsupported)
	gitIn(t, source, "config", "--unset-all", "core.symlinks")
	if _, err := checkWindowsSymlinks(t.Context(), source, base); err != nil {
		t.Fatalf("unset core.symlinks should use Git's default: %v", err)
	}
	gitIn(t, source, "config", "core.symlinks", "invalid")
	wantCode(t, requireSymlinkConfig(t.Context(), source), CodeWorkspace)
	gitIn(t, source, "config", "core.symlinks", "yes")
	if _, err := checkWindowsSymlinks(t.Context(), source, base); err != nil {
		t.Fatal(err)
	}
}

func TestPreflightChecksSymlinkSupportOnlyOnWindows(t *testing.T) {
	source := newSource(t)
	base := linkedBase(t, source)
	root := filepath.Join(filepath.Dir(source), "wt")
	gitIn(t, source, "config", "core.symlinks", "false")
	plain, err := Preflight(t.Context(), source, root)
	if err != nil || plain.needsLinkProbe {
		t.Fatalf("unexpected probe for ordinary files: %v", err)
	}
	_, err = PreflightAt(t.Context(), source, root, base)
	if runtime.GOOS == "windows" {
		wantCode(t, err, CodeSymlinksUnsupported)
	} else if err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, source, "config", "core.symlinks"); got != "false" {
		t.Fatalf("preflight changed core.symlinks to %q", got)
	}
	gitIn(t, source, "config", "core.symlinks", "true")
	recorded, err := PreflightAt(t.Context(), source, root, base)
	if err != nil || recorded.needsLinkProbe != (runtime.GOOS == "windows") {
		t.Fatalf("wrong probe decision for recorded base: %v", err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("preflight created a root or cannot inspect it: %v", err)
	}
}
