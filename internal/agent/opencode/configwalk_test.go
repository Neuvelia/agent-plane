package opencode

import (
	"os"
	"path/filepath"
	"testing"
)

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

// roadmap: F1.2g-AC3
// Owner decision A (ADR-0057): the user-level `~/.opencode` directory in the
// real home, an ancestor of the workspace, is skipped even when it holds
// configuration, because the CLI runs with a private HOME.
func TestHomeAncestorUserLevelConfigIsSkipped(t *testing.T) {
	for _, rel := range []string{".opencode/opencode.json", ".opencode/plugin/x.ts", ".opencode/bin/opencode"} {
		t.Run(rel, func(t *testing.T) {
			a, home, workspace := homeAdapter(t)
			writeUnder(t, home, rel)
			if err := checkWorkspaceConfig(workspace, a.configWalk()); err != nil {
				t.Fatalf("user-level config in the home directory failed the workspace: %v", err)
			}
		})
	}
}

// roadmap: F1.2g-AC3
// In the home directory, project-style config that is not user-level still
// fails closed.
func TestHomeAncestorProjectConfigStillFails(t *testing.T) {
	for _, rel := range []string{"opencode.json", "opencode.jsonc"} {
		t.Run(rel, func(t *testing.T) {
			a, home, workspace := homeAdapter(t)
			writeUnder(t, home, rel)
			requireKind(t, checkWorkspaceConfig(workspace, a.configWalk()), "opencode_config")
		})
	}
}

// roadmap: F1.2g-AC3
// The same user-level directory in an ancestor that is not the home directory
// fails.
func TestNonHomeAncestorUserLevelConfigFails(t *testing.T) {
	a, home, workspace := homeAdapter(t)
	writeUnder(t, filepath.Join(home, "src"), ".opencode/opencode.json")
	requireKind(t, checkWorkspaceConfig(workspace, a.configWalk()), "opencode_config")
}

// roadmap: F1.2g-AC3
// A workspace that is itself the home directory is checked in full.
func TestWorkspaceRootUserLevelConfigFailsEvenAtHome(t *testing.T) {
	a, home, _ := homeAdapter(t)
	writeUnder(t, home, ".opencode/opencode.json")
	requireKind(t, checkWorkspaceConfig(home, a.configWalk()), "opencode_config")
}

// roadmap: F1.2g-AC3
// A workspace reached through a symlink stops at the boundary: the walk
// compares resolved paths, so it does not step past the boundary into the
// directory above it.
func TestSymlinkedWorkspaceStopsAtTheBoundary(t *testing.T) {
	boundary, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(boundary, "outer", "ws"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeUnder(t, filepath.Dir(boundary), "opencode.json")
	link := filepath.Join(filepath.Dir(boundary), "link")
	if err := os.Symlink(boundary, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := checkWorkspaceConfig(filepath.Join(link, "outer", "ws"), configWalk{boundary: link}); err != nil {
		t.Fatalf("the walk stepped past the boundary: %v", err)
	}
}
