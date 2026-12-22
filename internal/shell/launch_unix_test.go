//go:build !windows

package shell

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
)

// writeTool writes an executable script named tool into a new directory. It
// prints label and the path it was started from and creates "started" next to
// itself, so a test can tell which binary ran.
func writeTool(t *testing.T, label string) (dir, path string) {
	t.Helper()
	dir = t.TempDir()
	path = filepath.Join(dir, "tool")
	script := "#!/bin/sh\n: > \"${0%/*}/started\"\nprintf '%s|%s' '" + label + "' \"$0\"\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir, path
}

func runTool(t *testing.T, node graph.NodeDefinition, policy LaunchPolicy) (string, error) {
	t.Helper()
	result, err := (Executor{}).execute(context.Background(), Request{NodeID: "worker", Node: node, Launch: policy})
	return result.Stdout, err
}

// roadmap: F3.9-AC3
func TestNodeEnvPathDoesNotChangeCheckedAndLaunchedPath(t *testing.T) {
	runnerDir, runnerTool := writeTool(t, "runner")
	nodeDir, nodeTool := writeTool(t, "node")
	t.Setenv("PATH", runnerDir)
	node := graph.NodeDefinition{Type: "shell", Config: graph.NodeConfig{
		"command": "tool", "env": map[string]string{"PATH": nodeDir},
	}}
	want := "runner|" + runnerTool
	if got, err := runTool(t, node, LaunchPolicy{}); err != nil || got != want {
		t.Fatalf("unrestricted launch = %q / %v, want %q", got, err, want)
	}
	for _, entry := range []string{"tool", runnerTool} {
		got, err := runTool(t, node, LaunchPolicy{Commands: graph.CommandSet{Declared: true, Names: []string{entry}}})
		if err != nil || got != want {
			t.Fatalf("allowlist %q = %q / %v, want %q", entry, got, err, want)
		}
	}
	runnerMarker := filepath.Join(runnerDir, "started")
	if err := os.Remove(runnerMarker); err != nil {
		t.Fatal(err)
	}
	_, err := runTool(t, node, LaunchPolicy{Commands: graph.CommandSet{Declared: true, Names: []string{nodeTool}}})
	requireRefused(t, err, runnerMarker, events.PolicyPermissionCommands, events.PolicyReasonLaunchRefused)
	if _, statErr := os.Stat(filepath.Join(nodeDir, "started")); !os.IsNotExist(statErr) {
		t.Fatalf("the binary on the node's PATH ran (stat: %v)", statErr)
	}
}

func TestRelativeCommandIsResolvedAgainstCwdOnce(t *testing.T) {
	dir, tool := writeTool(t, "local")
	node := graph.NodeDefinition{Type: "shell", Config: graph.NodeConfig{"command": "./tool", "cwd": dir}}
	got, err := runTool(t, node, LaunchPolicy{Commands: graph.CommandSet{Declared: true, Names: []string{tool}}})
	if err != nil || got != "local|"+dir+"/./tool" {
		t.Fatalf("relative command = %q / %v", got, err)
	}
}

func TestBareAllowlistNameDoesNotMatchALocalFileOfTheSameName(t *testing.T) {
	runnerDir, _ := writeTool(t, "runner")
	localDir, _ := writeTool(t, "local")
	t.Setenv("PATH", runnerDir)
	node := graph.NodeDefinition{Type: "shell", Config: graph.NodeConfig{"command": "./tool", "cwd": localDir}}
	_, err := runTool(t, node, LaunchPolicy{Commands: graph.CommandSet{Declared: true, Names: []string{"tool"}}})
	requireRefused(t, err, filepath.Join(localDir, "started"), events.PolicyPermissionCommands, events.PolicyReasonLaunchRefused)
}

func TestAllowlistComparesPathsAfterSymlinks(t *testing.T) {
	_, tool := writeTool(t, "target")
	link := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(tool, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	node := graph.NodeDefinition{Type: "shell", Config: graph.NodeConfig{"command": link}}
	got, err := runTool(t, node, LaunchPolicy{Commands: graph.CommandSet{Declared: true, Names: []string{tool}}})
	if err != nil || got != "target|"+link {
		t.Fatalf("symlinked command = %q / %v, want it started from the link path", got, err)
	}
}

// The kernel resolves ".." in a relative command or cwd after following a
// symbolic link in cwd; a lexical join would pick a different binary than exec.Cmd did
// before T5.
func TestRelativeCommandWithDotDotFollowsSymlinkedCwd(t *testing.T) {
	root := t.TempDir()
	realBin := filepath.Join(root, "real", "bin")
	lexicalBin := filepath.Join(root, "bin")
	for _, dir := range []string{realBin, lexicalBin, filepath.Join(root, "real", "work")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for dir, label := range map[string]string{realBin: "physical", lexicalBin: "lexical"} {
		script := "#!/bin/sh\nprintf '" + label + "'\n"
		if err := os.WriteFile(filepath.Join(dir, "tool"), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(filepath.Join(root, "real", "work"), link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for command, cwd := range map[string]string{"../bin/tool": link, "./bin/tool": link + "/.."} {
		node := graph.NodeDefinition{Type: "shell", Config: graph.NodeConfig{"command": command, "cwd": cwd}}
		if got, err := runTool(t, node, LaunchPolicy{}); err != nil || got != "physical" {
			t.Fatalf("%s in %s = %q / %v, want the binary the kernel resolves from cwd", command, cwd, got, err)
		}
	}
}
