//go:build windows

package shell

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

func TestAllowlistComparesWindowsPathsWithoutCase(t *testing.T) {
	node, marker := launchNode(t)
	allowed := graph.CommandSet{Declared: true, Names: []string{strings.ToUpper(os.Args[0])}}
	requireStarted(t, runLaunch(node, LaunchPolicy{Commands: allowed}), marker)
}

// roadmap: F3.9-AC3
func TestWindowsLauncherUsesOnlyRunnerPath(t *testing.T) {
	node, marker := launchNode(t)
	tool := filepath.Base(os.Args[0])
	dir := t.TempDir()
	other := filepath.Join(dir, tool)
	// The node's PATH shadows the runner's helper with an unusable file.
	if err := os.WriteFile(other, []byte("not an executable"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(os.Args[0]))
	node.Config["command"] = tool
	node.Config["env"].(map[string]string)["PATH"] = dir
	allowed := graph.CommandSet{Declared: true, Names: []string{other}}
	requireRefused(t, runLaunch(node, LaunchPolicy{Commands: allowed}), marker, events.PolicyPermissionCommands, events.PolicyReasonLaunchRefused)
	allowed.Names = []string{os.Args[0]}
	requireStarted(t, runLaunch(node, LaunchPolicy{Commands: allowed}), marker)
}
