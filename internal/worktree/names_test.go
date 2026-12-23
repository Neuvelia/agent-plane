package worktree

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestShortDirectoryNameIsFixedLengthAndDependsOnBothIDs(t *testing.T) {
	name := shortDirectoryName(runID, nodeA)
	if !regexp.MustCompile(`^agentplane-[0-9a-f]{16}$`).MatchString(name) {
		t.Fatalf("name %q", name)
	}
	if name != shortDirectoryName(runID, nodeA) || name == shortDirectoryName(runID, nodeB) || name == shortDirectoryName(nodeA, nodeA) {
		t.Fatal("the name must be a function of the run and the node run")
	}
}

func TestCheckPathLengthCountsTheWholePathInUTF16Units(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "cache", "wt")
	fits := 259 - len(root) - len("/agentplane-0123456789abcdef/")
	for _, tc := range []struct {
		name, files string
		tooLong     bool
	}{
		{"empty tree", "", false},
		{"exactly at the limit", "a.txt\x00" + strings.Repeat("x", fits) + "\x00", false},
		{"one over", "a.txt\x00" + strings.Repeat("x", fits+1) + "\x00b.txt\x00", true},
		{"two bytes, one unit", strings.Repeat("ż", fits), false},
		{"one rune, two units", strings.Repeat("😀", fits/2+1), true},
	} {
		err := checkPathLength(root, tc.files, 259)
		if (err != nil) != tc.tooLong {
			t.Errorf("%s: %v", tc.name, err)
		}
		if tc.tooLong && err != nil {
			wantCode(t, err, CodePathTooLong)
		}
	}
	wantCode(t, checkPathLength(string(filepath.Separator)+strings.Repeat("r", 300), "a", 259), CodePathTooLong)
}
