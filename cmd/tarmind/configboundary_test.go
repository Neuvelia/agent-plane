package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
)

// tempRoot is the symlink-resolved per-test parent of t.TempDir directories.
// End-to-end adapter tests bound the CLI adapters' configuration walk there,
// so a stray `.env`, `.cursor` or similar entry above it on the host (for
// example in /tmp) cannot fail them.
func tempRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(filepath.Dir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// boundedContext is a background context whose `run` builds adapters with
// the configuration walk stopped at tempRoot(t).
func boundedContext(t *testing.T) context.Context {
	t.Helper()
	return context.WithValue(context.Background(), configBoundaryKey{}, tempRoot(t))
}

// plantFile writes a configuration file at path, creating its directory.
func plantFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// roadmap: F1.2d-AC3
// The production table walks past the workspace's parent and fails on a
// configuration entry there; the same table bounded at the workspace does
// not. A background context carries no boundary, so `run` without a test
// context keeps the production walk.
func TestOnlyTheBoundedTableStopsTheConfigWalk(t *testing.T) {
	entries := map[agent.AdapterID]string{cursorAdapterID: ".cursor/cli.json", grokAdapterID: ".env"}
	for id, entry := range entries {
		t.Run(string(id), func(t *testing.T) {
			workspace := scanRepo(t)
			plantFile(t, filepath.Join(filepath.Dir(workspace), entry))
			missing := filepath.Join(t.TempDir(), "missing-cli")
			production, _ := installedAdapters().row(id)
			bounded, _ := adaptersWithin(workspace).row(id)
			in := agent.AgentExecutionInput{Workspace: workspace, Task: "t"}
			if _, err := production.adapter(missing).Execute(context.Background(), in); err == nil || !strings.Contains(err.Error(), "configuration") {
				t.Fatalf("the production walk did not reach the parent: %v", err)
			}
			if _, err := bounded.adapter(missing).Execute(context.Background(), in); err == nil || strings.Contains(err.Error(), "configuration") {
				t.Fatalf("the bounded walk: %v", err)
			}
		})
	}
	if got := configBoundary(context.Background()); got != "" {
		t.Fatalf("a background context carries the boundary %q", got)
	}
}
