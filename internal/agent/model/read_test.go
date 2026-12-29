package model

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
)

// swapped opens a workspace whose seam replaces what is on disk between the look
// at a file and its open, as a concurrent process could.
func swapped(t *testing.T, swap func(root, outside string) error) workspace {
	t.Helper()
	outside := tree(t, map[string]string{"a.txt": "outside\n"})
	root := tree(t, map[string]string{"dir/a.txt": "inside\n"})
	w, err := openWorkspace(root, []string{"dir/a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	w.looked = func(string) {
		if err := swap(w.root, outside); err != nil {
			t.Skipf("the file system refuses the swap: %v", err)
		}
	}
	return w
}

func replaceFileWithLink(root, outside string) error {
	name := filepath.Join(root, "dir", "a.txt")
	return errors.Join(os.Remove(name), os.Symlink(filepath.Join(outside, "a.txt"), name))
}

func replaceParentWithLink(root, outside string) error {
	dir := filepath.Join(root, "dir")
	return errors.Join(os.Rename(dir, dir+".old"), os.Symlink(outside, dir))
}

func replaceFileWithAnother(root, outside string) error {
	return os.Rename(filepath.Join(outside, "a.txt"), filepath.Join(root, "dir", "a.txt"))
}

func TestFileSwappedAfterTheLookIsNotRead(t *testing.T) {
	for name, swap := range map[string]func(string, string) error{
		"file for a link": replaceFileWithLink, "parent for a link": replaceParentWithLink, "another file": replaceFileWithAnother,
	} {
		t.Run(name, func(t *testing.T) {
			state, _, err := swapped(t, swap).read("dir/a.txt")
			if !errors.Is(err, errChanged) || len(state.data) != 0 {
				t.Fatalf("read %q, err=%v", state.data, err)
			}
			blocks, rejection := parse(edit("dir/a.txt", "outside\n", "x\n"))
			if rejection != nil {
				t.Fatal(rejection)
			}
			if states, _, err := swapped(t, swap).inspect(blocks); !errors.Is(err, errChanged) || states != nil {
				t.Fatalf("applier: states=%v err=%v", states, err)
			}
		})
	}
}

// A parent swapped while locate walked it gives a look at the outside file.
func TestParentSwappedDuringTheWalkIsRefused(t *testing.T) {
	w := swapped(t, func(string, string) error { return nil })
	outside := tree(t, map[string]string{"a.txt": "outside\n"})
	dir := filepath.Join(w.root, "dir")
	if err := errors.Join(os.Rename(dir, dir+".old"), os.Symlink(outside, dir)); err != nil {
		t.Skipf("symbolic links are not available: %v", err)
	}
	seen, err := lstatPinned(filepath.Join(dir, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if data, err := w.readLocated("dir/a.txt", seen); !errors.Is(err, errChanged) || data != nil {
		t.Fatalf("read %q, err=%v", data, err)
	}
}

func TestPromptOfAnUnchangedWorkspaceStillReads(t *testing.T) {
	root := tree(t, map[string]string{"dir/a.txt": "inside\n"})
	if _, err := buildPrompt(agent.AgentExecutionInput{Task: "t", Workspace: root, AllowedPaths: []string{"dir/a.txt"}}); err != nil {
		t.Fatal(err)
	}
}
