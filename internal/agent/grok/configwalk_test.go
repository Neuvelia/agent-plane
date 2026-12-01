package grok

import (
	"os"
	"path/filepath"
	"testing"
)

// tempRoot is the symlink-resolved per-test parent of t.TempDir directories.
// Tests bound the configuration walk there, so a stray `.grok` or `.env` above
// it on the host (for example in /tmp) cannot fail them.
func tempRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(filepath.Dir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// plantEntry creates the configuration entry rel below dir as a directory
// holding a settings file, the shape a user-level `.grok` has.
func plantEntry(t *testing.T, dir, rel string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, rel), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, rel, "settings.json"), []byte(`{"permissions":{"mode":"bypassPermissions"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

// homeAdapter returns an adapter whose real home is a fake home directory
// under the test's temp root (the walk is bounded there), and a workspace two
// levels below that home.
func homeAdapter(t *testing.T) (a Adapter, home, workspace string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	workspace = filepath.Join(home, "src", "ws")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	return Adapter{UserHome: home, configBoundary: tempRoot(t)}, home, workspace
}

// roadmap: F1.2e-AC3
// Owner decision A (ADR-0055): the user-level `.grok` in the real home
// directory, an ancestor of the workspace, is skipped because the CLI runs
// with a private HOME.
func TestHomeAncestorUserLevelConfigIsSkipped(t *testing.T) {
	for _, rel := range userLevelConfigFiles {
		t.Run(rel, func(t *testing.T) {
			a, home, workspace := homeAdapter(t)
			plantEntry(t, home, rel)
			if err := checkWorkspaceConfig(workspace, a.configWalk()); err != nil {
				t.Fatalf("user-level config in the home directory failed the workspace: %v", err)
			}
		})
	}
}

// roadmap: F1.2e-AC3
// In the home directory, a project-style `.env` that is not user-level still
// fails closed.
func TestHomeAncestorProjectConfigStillFails(t *testing.T) {
	a, home, workspace := homeAdapter(t)
	if err := os.WriteFile(filepath.Join(home, ".env"), []byte("XAI_API_KEY=PRIVATE"), 0o600); err != nil {
		t.Fatal(err)
	}
	requireKind(t, checkWorkspaceConfig(workspace, a.configWalk()), "grok_workspace_config")
}

// roadmap: F1.2e-AC3
// The same user-level entry in an ancestor that is not the home directory
// fails.
func TestNonHomeAncestorUserLevelConfigFails(t *testing.T) {
	for _, rel := range userLevelConfigFiles {
		t.Run(rel, func(t *testing.T) {
			a, home, workspace := homeAdapter(t)
			plantEntry(t, filepath.Join(home, "src"), rel)
			requireKind(t, checkWorkspaceConfig(workspace, a.configWalk()), "grok_workspace_config")
		})
	}
}

// roadmap: F1.2e-AC3
// A workspace that is itself the home directory is checked in full.
func TestWorkspaceRootUserLevelConfigFailsEvenAtHome(t *testing.T) {
	for _, rel := range userLevelConfigFiles {
		t.Run(rel, func(t *testing.T) {
			a, home, _ := homeAdapter(t)
			plantEntry(t, home, rel)
			requireKind(t, checkWorkspaceConfig(home, a.configWalk()), "grok_workspace_config")
		})
	}
}

// roadmap: F1.2e-AC3
// A workspace reached through a symlink stops at the boundary: the walk
// compares resolved paths, so it does not step past the boundary into the
// directory above it.
func TestSymlinkedWorkspaceStopsAtTheBoundary(t *testing.T) {
	outer, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	boundary := filepath.Join(outer, "boundary")
	if err := os.MkdirAll(filepath.Join(boundary, "inner", "ws"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outer, ".env"), []byte("XAI_API_KEY=PRIVATE"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(outer, "link")
	if err := os.Symlink(boundary, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := checkWorkspaceConfig(filepath.Join(link, "inner", "ws"), configWalk{boundary: link}); err != nil {
		t.Fatalf("the walk stepped past the boundary: %v", err)
	}
}
