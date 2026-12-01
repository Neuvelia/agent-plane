package cursor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentplane/internal/agent/cliproc"
)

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
			err := checkWorkspaceConfig(workspace, cliproc.UserHome{})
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
	if err := checkWorkspaceConfig(workspace, cliproc.UserHome{}); err != nil {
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
			adapter := Adapter{UserHome: home}
			if err := checkWorkspaceConfig(workspace, adapter.userHome()); err != nil {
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
	err := checkWorkspaceConfig(workspace, Adapter{UserHome: home}.userHome())
	requireKind(t, err, "cursor_workspace_config")
}

// roadmap: F1.2d-AC3
// The same user-level file in an ancestor that is not the home directory fails.
func TestNonHomeAncestorUserLevelConfigFails(t *testing.T) {
	for _, rel := range userLevelConfigFiles {
		t.Run(rel, func(t *testing.T) {
			home, workspace := homeWorkspace(t)
			plantConfig(t, filepath.Join(home, "src"), rel)
			err := checkWorkspaceConfig(workspace, Adapter{UserHome: home}.userHome())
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
			err := checkWorkspaceConfig(home, Adapter{UserHome: home}.userHome())
			requireKind(t, err, "cursor_workspace_config")
		})
	}
}
