package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/testenv"
)

// The built CLI end to end: a Shell unit bind-mounts a throwaway directory in
// its worktree and is accepted.
func TestCLIShellIsolationKeepsAWorktreeWithAMount(t *testing.T) {
	t.Parallel()
	testenv.RequireBindMounts(t)
	mount, err := exec.LookPath("mount")
	if err != nil {
		t.Skip("the mount command is not installed")
	}
	f := newShellIsolationFixture(t)
	behind := t.TempDir()
	if err := os.WriteFile(filepath.Join(behind, "f"), []byte("keep me\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	testenv.UnmountAtCleanup(t, filepath.Join(f.root, "*", "sub", "dir"))
	node := shellIsolationNode("a", f.source, fmt.Sprintf("echo x >made.txt && %s --bind '%s' sub/dir", mount, behind))
	doc, stdout, exit := f.run(t, f.source, "units: [a]\n", node, f.source)
	if got, err := os.ReadFile(filepath.Join(behind, "f")); err != nil || string(got) != "keep me\n" {
		t.Errorf("the file behind the mount = %q, %v", got, err)
	}
	if exit != 0 || doc.Isolation == nil || len(doc.Isolation.Units) != 1 || !doc.Isolation.Units[0].Integrated {
		t.Fatalf("the unit was not delivered: exit=%d %s", exit, stdout)
	}
	retained := doc.Isolation.Retained
	if len(retained) != 1 || retained[0].Reason != "cleanup_failed" || !strings.Contains(retained[0].Advice, strconv.Quote(filepath.Join(retained[0].Path, "sub", "dir"))) {
		t.Fatalf("retained %+v does not name the mount", retained)
	}
	if _, err := os.Stat(filepath.Join(retained[0].Path, "made.txt")); err != nil {
		t.Fatalf("the worktree was not kept: %v", err)
	}
	if !strings.Contains(stdout, `"cleanup_error":"mount_check_failed"`) {
		t.Fatalf("no cleanup error in the events: %s", stdout)
	}
}
