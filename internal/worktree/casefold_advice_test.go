package worktree

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The steps of renameAdvice, on a checkout where one file or folder stands for
// two index entries. Windows and macOS disks make it so; elsewhere the test
// does.
func TestTheAdviceForACollisionKeepsBothContents(t *testing.T) {
	cases := []struct {
		name                   string
		kept, renamed, newName string
		keptFile, renamedFile  string // below a folder; empty for files
	}{
		{"files", "Read.txt", "read.txt", "notes.txt", "", ""},
		{"folders", "Dir", "dir", "other", "one", "two"},
		{"folders with a file of the same name", "Dir", "dir", "other", "same", "same"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := newSource(t)
			kept, renamed := filepath.Join(c.kept, c.keptFile), filepath.Join(c.renamed, c.renamedFile)
			checkOutCollision(t, src, kept, renamed)
			moved := filepath.Join(c.newName, c.renamedFile)
			root := filepath.Join(filepath.Dir(src), "wt")
			rules := baseRules{unusable: rejectUnusableSource("HEAD"), caseRules: func(string) (caseRules, error) { return insensitive, nil }}
			_, err := preflight(t.Context(), src, root, rules)
			wantCode(t, err, CodeCaseCollision)

			gitIn(t, src, "mv", c.renamed, c.newName)
			gitIn(t, src, "commit", "-q", "-m", "rename")
			_, err = preflight(t.Context(), src, root, rules)
			wantCode(t, err, CodeDirtyTracked) // what the restore is for
			gitIn(t, src, "restore", "--", c.kept, c.newName)

			if _, err := preflight(t.Context(), src, root, rules); err != nil {
				t.Fatalf("the source is still refused: %v", err)
			}
			for path, want := range map[string]string{kept: "kept", moved: "renamed"} {
				if got := gitIn(t, src, "show", "HEAD:"+filepath.ToSlash(path)); got != want {
					t.Errorf("%s is committed as %q, want %q", path, got, want)
				}
				if got, err := os.ReadFile(filepath.Join(src, path)); err != nil || string(got) != want {
					t.Errorf("%s on disk is %q (%v), want %q", path, got, err, want)
				}
			}
		})
	}
}

// checkOutCollision checks out a commit that holds kept and renamed. A disk
// that holds both is brought to the state of one that does not: everything is
// under the renamed name, with the content of kept where both had a file.
func checkOutCollision(t *testing.T, src, kept, renamed string) {
	t.Helper()
	blobs := map[string]string{}
	for path, content := range map[string]string{kept: "kept", renamed: "renamed"} {
		command := gitCommand(t, src, "hash-object", "-w", "--stdin")
		command.Stdin = strings.NewReader(content)
		blob, err := command.Output()
		if err != nil {
			t.Fatal(err)
		}
		blobs[filepath.ToSlash(path)] = strings.TrimSpace(string(blob))
	}
	gitIn(t, src, "reset", "-q", "--hard", commitBlobs(t, src, blobs))
	top, _, _ := strings.Cut(filepath.ToSlash(kept), "/")
	if sameEntry(t, src, top, strings.ToLower(top)) {
		return
	}
	gitIn(t, src, "config", "core.ignorecase", "true")
	if err := os.Rename(filepath.Join(src, kept), filepath.Join(src, strings.ToLower(top), strings.TrimPrefix(kept, top))); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(src, top)); err != nil {
		t.Fatal(err)
	}
}

func sameEntry(t *testing.T, dir, first, second string) bool {
	t.Helper()
	a, err := os.Stat(filepath.Join(dir, first))
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.Stat(filepath.Join(dir, second))
	if err != nil {
		t.Fatal(err)
	}
	return os.SameFile(a, b)
}
