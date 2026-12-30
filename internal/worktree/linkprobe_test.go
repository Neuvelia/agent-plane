package worktree

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// roadmap: F3.1-AC8
func TestLinkProbeRefusalCleansOnlyCreatedDirectories(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "cache", "wt")
	refused := errors.New("no symlink privilege")
	reject := func(path string) error {
		if info, err := os.Lstat(path); err != nil || !info.IsDir() {
			t.Fatalf("probe ran before root creation: %v", err)
		}
		return refused
	}
	_, err := newManager(root, reject)
	wantCode(t, err, CodeSymlinksUnsupported)
	if !errors.Is(err, refused) {
		t.Fatalf("lost refusal: %v", err)
	}
	if _, err := os.Lstat(filepath.Dir(root)); !os.IsNotExist(err) {
		t.Fatalf("created folders survived: %v", err)
	}
	if _, err := NewManager(root); err != nil {
		t.Fatal(err)
	}
	_, err = newManager(root, reject)
	wantCode(t, err, CodeSymlinksUnsupported)
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatalf("changed existing root: %v %v", entries, err)
	}
}

// roadmap: F3.1-AC8
func TestLinkProbeCannotRemoveANonemptyDirectory(t *testing.T) {
	root := filepath.Join(t.TempDir(), "cache", "wt")
	_, err := newManager(root, func(path string) error {
		writeFile(t, filepath.Join(path, "other"), "keep")
		return errors.New("cannot link")
	})
	wantCode(t, err, CodeSymlinksUnsupported)
	if content, err := os.ReadFile(filepath.Join(root, "other")); err != nil || string(content) != "keep" {
		t.Fatalf("lost unrelated file: %v", err)
	}
}

// roadmap: F3.1-AC8
func TestLinkProbeLeavesNoLink(t *testing.T) {
	root := filepath.Join(t.TempDir(), "wt")
	manager, err := NewManager(root)
	if err != nil {
		t.Fatal(err)
	}
	// A Windows runner may lack link privilege. Verify its capability independently.
	control := filepath.Join(root, "control")
	if err := os.Symlink("target", control); err == nil {
		if err := os.Remove(control); err != nil {
			t.Fatal(err)
		}
		if _, err := (Source{needsLinkProbe: true}).OpenManager(root, manager); err != nil {
			t.Fatal(err)
		}
	} else {
		_, err := (Source{needsLinkProbe: true}).OpenManager(root, manager)
		wantCode(t, err, CodeSymlinksUnsupported)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatalf("probe leaked: %v %v", entries, err)
	}
}

// roadmap: F3.1-AC8
func TestLinkProbeRefusesMissingCachedRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "wt")
	manager, err := NewManager(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	_, err = (Source{needsLinkProbe: true}).OpenManager(root, manager)
	wantCode(t, err, CodeWorktreeRoot)
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Fatalf("expected missing root, got %v", err)
	}
}
