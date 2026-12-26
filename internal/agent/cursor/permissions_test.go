package cursor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tempRoot is the symlink-resolved per-test parent of t.TempDir directories.
// Tests bound the configuration walk there, so a stray `.cursor` above it on
// the host (for example in /tmp) cannot fail them.
func tempRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(filepath.Dir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// plantConfig writes a Cursor configuration file rel below dir.
func plantConfig(t *testing.T, dir, rel string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(rel)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, rel), []byte(`{"mcpServers":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

// roadmap: F1.2d-AC3
// A configuration file in any ancestor directory of the workspace fails the
// run before the child starts, and the error does not name the directory.
func TestAncestorWorkspaceConfigFailsClosed(t *testing.T) {
	for _, rel := range workspaceConfigFiles {
		t.Run(rel, func(t *testing.T) {
			ancestor := t.TempDir()
			plantConfig(t, ancestor, rel)
			workspace := filepath.Join(ancestor, "outer", "ws")
			if err := os.MkdirAll(workspace, 0o700); err != nil {
				t.Fatal(err)
			}
			err := checkWorkspaceConfig(workspace, configWalk{boundary: tempRoot(t)})
			requireKind(t, err, "cursor_workspace_config")
			if !strings.Contains(err.Error(), "ancestor") || strings.Contains(err.Error(), ancestor) {
				t.Fatalf("error=%v", err)
			}
		})
	}
}

// roadmap: F1.2d-AC3
// Through the adapter, an ancestor configuration file stops the run before the
// child starts.
func TestAncestorWorkspaceConfigStopsTheChild(t *testing.T) {
	workspace := repo(t)
	plantConfig(t, filepath.Dir(workspace), ".cursor/mcp.json")
	marker := filepath.Join(t.TempDir(), "started")
	t.Setenv("CHILD_MARKER", marker)
	_, err := executeFake(t, workspace, "printf x >\"$CHILD_MARKER\"\n"+emit(recResult), "CHILD_MARKER")
	requireKind(t, err, "cursor_workspace_config")
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("the child started")
	}
}

// An ancestor .cursor directory without a configuration file, or a
// configuration file in a sibling directory, does not fail the workspace.
func TestUnrelatedCursorDirectoriesAreNotConfig(t *testing.T) {
	parent := t.TempDir()
	if err := os.MkdirAll(filepath.Join(parent, ".cursor", "rules"), 0o700); err != nil {
		t.Fatal(err)
	}
	plantConfig(t, filepath.Join(parent, "sibling"), ".cursor/mcp.json")
	workspace := filepath.Join(parent, "ws")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := checkWorkspaceConfig(workspace, configWalk{boundary: tempRoot(t)}); err != nil {
		t.Fatalf("unrelated .cursor directories failed the workspace: %v", err)
	}
}

// homeWorkspace returns a canonical fake home directory and a workspace two
// levels below it, so the home is an ancestor of the workspace.
func homeWorkspace(t *testing.T) (home, workspace string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	workspace = filepath.Join(home, "src", "ws")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	return home, workspace
}

// roadmap: F1.2d-AC3
// Owner decision A (ADR-0053 D4): user-level configuration in the real home
// directory, an ancestor of the workspace, is skipped because the CLI runs
// with a private HOME.
func TestHomeAncestorUserLevelConfigIsSkipped(t *testing.T) {
	for _, rel := range userLevelConfigFiles {
		t.Run(rel, func(t *testing.T) {
			home, workspace := homeWorkspace(t)
			plantConfig(t, home, rel)
			adapter := Adapter{UserHome: home, configBoundary: tempRoot(t)}
			if err := checkWorkspaceConfig(workspace, adapter.configWalk()); err != nil {
				t.Fatalf("user-level config in the home directory failed the workspace: %v", err)
			}
		})
	}
}

// roadmap: F1.2d-AC3
// In the home directory, project configuration that is not user-level still
// fails closed.
func TestHomeAncestorProjectConfigStillFails(t *testing.T) {
	home, workspace := homeWorkspace(t)
	plantConfig(t, home, ".cursor/cli.json")
	err := checkWorkspaceConfig(workspace, Adapter{UserHome: home, configBoundary: tempRoot(t)}.configWalk())
	requireKind(t, err, "cursor_workspace_config")
}

// roadmap: F1.2d-AC3
// The same user-level file in an ancestor that is not the home directory fails.
func TestNonHomeAncestorUserLevelConfigFails(t *testing.T) {
	for _, rel := range userLevelConfigFiles {
		t.Run(rel, func(t *testing.T) {
			home, workspace := homeWorkspace(t)
			plantConfig(t, filepath.Join(home, "src"), rel)
			err := checkWorkspaceConfig(workspace, Adapter{UserHome: home, configBoundary: tempRoot(t)}.configWalk())
			requireKind(t, err, "cursor_workspace_config")
		})
	}
}

// roadmap: F1.2d-AC3
// A workspace that is itself the home directory is checked in full.
func TestWorkspaceRootUserLevelConfigFailsEvenAtHome(t *testing.T) {
	for _, rel := range userLevelConfigFiles {
		t.Run(rel, func(t *testing.T) {
			home, _ := homeWorkspace(t)
			plantConfig(t, home, rel)
			err := checkWorkspaceConfig(home, Adapter{UserHome: home, configBoundary: tempRoot(t)}.configWalk())
			requireKind(t, err, "cursor_workspace_config")
		})
	}
}

// boundedWorkspace returns a canonical directory outer, a boundary directory
// below it reached through the symlink link, and a canonical workspace two
// levels below the boundary.
func boundedWorkspace(t *testing.T) (outer, link, workspace string) {
	t.Helper()
	outer, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	boundary := filepath.Join(outer, "boundary")
	workspace = filepath.Join(boundary, "inner", "ws")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	link = filepath.Join(outer, "link")
	if err := os.Symlink(boundary, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	return outer, link, workspace
}

// roadmap: F1.2d-AC3
// The walk stops at its boundary, also one given through a symlink: a file
// above the boundary is not inspected.
func TestWalkStopsAtTheBoundary(t *testing.T) {
	outer, link, workspace := boundedWorkspace(t)
	plantConfig(t, outer, ".cursor/cli.json")
	if err := checkWorkspaceConfig(workspace, configWalk{boundary: link}); err != nil {
		t.Fatalf("the walk stepped past the boundary: %v", err)
	}
}

// roadmap: F1.2d-AC3
// The boundary itself is inspected, so bounding the walk never skips the
// directory it names.
func TestBoundaryDirectoryIsStillChecked(t *testing.T) {
	_, link, workspace := boundedWorkspace(t)
	plantConfig(t, link, ".cursor/cli.json")
	requireKind(t, checkWorkspaceConfig(workspace, configWalk{boundary: link}), "cursor_workspace_config")
}

// roadmap: F1.2d-AC3
// WithConfigBoundary, the seam the CLI's end-to-end tests use, bounds the
// adapter's own walk and leaves the receiver unbounded.
func TestWithConfigBoundaryBoundsTheAdapterWalk(t *testing.T) {
	_, link, _ := boundedWorkspace(t)
	production := Adapter{}
	bounded := production.WithConfigBoundary(link)
	if bounded.configWalk().boundary != link || production.configWalk().boundary != "" {
		t.Fatalf("bounded=%q production=%q", bounded.configWalk().boundary, production.configWalk().boundary)
	}
}

// roadmap: F1.2d-AC3
// Every file the CLI reads that could set hooks or its sandbox refuses the
// workspace before the child starts.
func TestHookAndSandboxConfigStopsTheChild(t *testing.T) {
	for _, rel := range []string{".claude/settings.json", ".claude/settings.local.json", ".cursor/sandbox.json"} {
		t.Run(rel, func(t *testing.T) {
			workspace := repo(t)
			plantConfig(t, workspace, rel)
			marker := filepath.Join(t.TempDir(), "started")
			t.Setenv("CHILD_MARKER", marker)
			_, err := executeFake(t, workspace, "printf x >\"$CHILD_MARKER\"\n"+emit(recResult), "CHILD_MARKER")
			requireKind(t, err, "cursor_workspace_config")
			if _, statErr := os.Stat(marker); statErr == nil {
				t.Fatal("the child started")
			}
		})
	}
}

// roadmap: F1.2d-AC3
// The user-level Claude settings and sandbox file in the real home are skipped
// like the other user-level files; the local settings file is project
// configuration and still refuses there.
func TestHomeAncestorClaudeSettingsSplit(t *testing.T) {
	home, workspace := homeWorkspace(t)
	walk := Adapter{UserHome: home, configBoundary: tempRoot(t)}.configWalk()
	plantConfig(t, home, ".claude/settings.json")
	plantConfig(t, home, ".cursor/sandbox.json")
	if err := checkWorkspaceConfig(workspace, walk); err != nil {
		t.Fatalf("user-level files in the home directory failed the workspace: %v", err)
	}
	plantConfig(t, home, ".claude/settings.local.json")
	requireKind(t, checkWorkspaceConfig(workspace, walk), "cursor_workspace_config")
}
