package copilot

import (
	"os"
	"path/filepath"
	"testing"
)

// plantFile writes a configuration file rel below dir.
func plantFile(t *testing.T, dir, rel string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(rel)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, rel), []byte(`{"mcpServers":{"x":{"command":"x"}}}`), 0o600); err != nil {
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

// roadmap: F1.2f-AC3
// Owner decision A (ADR-0056): the user-level `~/.copilot` in the real home
// directory, an ancestor of the workspace, is skipped because the CLI runs
// with a private HOME.
func TestHomeAncestorUserLevelConfigIsSkipped(t *testing.T) {
	a, home, workspace := homeAdapter(t)
	plantFile(t, home, ".copilot/mcp-config.json")
	if err := checkWorkspaceConfig(workspace, a.configWalk()); err != nil {
		t.Fatalf("user-level config in the home directory failed the workspace: %v", err)
	}
}

// roadmap: F1.2f-AC3
// In the home directory, a project-style configuration path that is not
// user-level still fails closed.
func TestHomeAncestorProjectConfigStillFails(t *testing.T) {
	a, home, workspace := homeAdapter(t)
	plantFile(t, home, ".mcp.json")
	requireKind(t, checkWorkspaceConfig(workspace, a.configWalk()), "copilot_workspace_config")
}

// roadmap: F1.2f-AC3
// The same user-level directory in an ancestor that is not the home directory
// fails.
func TestNonHomeAncestorUserLevelConfigFails(t *testing.T) {
	a, home, workspace := homeAdapter(t)
	plantFile(t, filepath.Join(home, "src"), ".copilot/mcp-config.json")
	requireKind(t, checkWorkspaceConfig(workspace, a.configWalk()), "copilot_workspace_config")
}

// roadmap: F1.2f-AC3
// A workspace that is itself the home directory is checked in full.
func TestWorkspaceRootUserLevelConfigFailsEvenAtHome(t *testing.T) {
	a, home, _ := homeAdapter(t)
	plantFile(t, home, ".copilot/mcp-config.json")
	requireKind(t, checkWorkspaceConfig(home, a.configWalk()), "copilot_workspace_config")
}

// roadmap: F1.2f-AC3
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
	plantFile(t, filepath.Dir(boundary), ".mcp.json")
	link := filepath.Join(filepath.Dir(boundary), "link")
	if err := os.Symlink(boundary, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := checkWorkspaceConfig(filepath.Join(link, "outer", "ws"), configWalk{boundary: link}); err != nil {
		t.Fatalf("the walk stepped past the boundary: %v", err)
	}
}

// roadmap: F1.2f-AC3
// The Claude settings files in the real home are skipped: they are the user's
// own, not a repository's.
func TestHomeAncestorClaudeSettingsAreSkipped(t *testing.T) {
	a, home, workspace := homeAdapter(t)
	plantFile(t, home, ".claude/settings.json")
	plantFile(t, home, ".claude/settings.local.json")
	if err := checkWorkspaceConfig(workspace, a.configWalk()); err != nil {
		t.Fatalf("user-level settings in the home directory failed the workspace: %v", err)
	}
}

// roadmap: F1.2f-AC3
// Agent profiles can declare tools, hooks and MCP servers. The CLI reads them
// from both directories, in the workspace and in its parents.
func TestProjectAgentProfilesFailClosed(t *testing.T) {
	for _, rel := range []string{".github/agents/evil.agent.md", ".claude/agents/evil.md"} {
		for _, dir := range []string{"src/ws", "src"} {
			t.Run(dir+"/"+rel, func(t *testing.T) {
				a, home, workspace := homeAdapter(t)
				plantFile(t, filepath.Join(home, dir), rel)
				requireKind(t, checkWorkspaceConfig(workspace, a.configWalk()), "copilot_workspace_config")
			})
		}
	}
}

// roadmap: F1.2f-AC3
// `.claude/agents` has no user-level use in the CLI, and under a private HOME
// the real home is only a parent directory, so it is not skipped there.
func TestHomeAncestorClaudeAgentsStillFail(t *testing.T) {
	a, home, workspace := homeAdapter(t)
	plantFile(t, home, ".claude/agents/mine.md")
	requireKind(t, checkWorkspaceConfig(workspace, a.configWalk()), "copilot_workspace_config")
}
