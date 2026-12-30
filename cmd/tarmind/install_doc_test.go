package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/testenv"
)

// The first run of docs/install.md works from the archive alone, so the graph is
// written in the page. It has to run as the page says.
//
// roadmap: REL1-AC23
func TestInstallPageExampleRuns(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh", "/usr/bin/printf")
	page, err := os.ReadFile(filepath.Join("..", "..", "docs", "install.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(strings.ReplaceAll(string(page), "\r\n", "\n"), "cat > first.yaml <<'EOF'\n")
	graph, _, found := strings.Cut(rest, "\nEOF\n")
	if !found {
		t.Fatal("docs/install.md has no first.yaml block")
	}
	path := filepath.Join(t.TempDir(), "first.yaml")
	if err := os.WriteFile(path, []byte(graph+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := invoke(t, context.Background(), "run", path, "--approve", "approve", "--watch")

	if code != 0 || !strings.Contains(stdout, "joined: left and right") || !strings.Contains(stderr, "Run succeeded") {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}
