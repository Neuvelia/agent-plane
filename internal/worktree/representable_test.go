package worktree

import (
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestRepresentableWindowsPaths(t *testing.T) {
	bad := []string{"aux.c", "CON", "conin$", "ConOut$.x", "PRN .txt", "NuL", "com1", "LPT9.txt", "Lpt¹", "Com²", "COM³.x",
		"x.", "x ", ".GiT", "GIT~1", ".git::$INDEX_ALLOCATION", "bad\xff"}
	for _, character := range ":?*<>|\"\\\n\x01\x1f" {
		bad = append(bad, "a"+string(character)+"b")
	}
	for _, name := range bad {
		path := "d/" + name + "/file"
		err := checkRepresentablePaths("normal\x00" + path + "\x00")
		refusal := wantCode(t, err, CodeUnrepresentablePath)
		if !strings.Contains(refusal.Message, strconv.Quote(path)) {
			t.Errorf("missing quoted path %q in %q", path, refusal.Message)
		}
	}
	if err := checkRepresentablePaths("com10/.github/auxiliary\x00git~10/LPT0/🚀.txt\x00"); err != nil {
		t.Fatal(err)
	}
}

// Build a commit without ever checking out or indexing the forbidden name.
func TestPreflightChecksWindowsNamesInTheRecordedTree(t *testing.T) {
	src := newSource(t)
	blob := gitIn(t, src, "rev-parse", "HEAD:a.txt")
	command := gitCommand(t, src, "mktree")
	command.Stdin = strings.NewReader("100644 blob " + blob + "\taux.c\n")
	tree, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("mktree: %v: %s", err, tree)
	}
	base := gitIn(t, src, "commit-tree", strings.TrimSpace(string(tree)), "-m", "device")
	root := filepath.Join(filepath.Dir(src), "wt")
	_, err = PreflightAt(t.Context(), src, root, base)
	if runtime.GOOS == "windows" {
		wantCode(t, err, CodeUnrepresentablePath)
	} else if err != nil {
		t.Fatal(err)
	}
}
