package cursor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
			err := checkWorkspaceConfig(workspace)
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
	if err := checkWorkspaceConfig(workspace); err != nil {
		t.Fatalf("unrelated .cursor directories failed the workspace: %v", err)
	}
}
