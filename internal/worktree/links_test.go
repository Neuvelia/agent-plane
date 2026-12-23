package worktree

import (
	"os"
	"path/filepath"
	"testing"
)

const stagedEntry = "100644 e69de29bb2d1d6434b8b29ae775ad8c2e48c5391 0\t"

func TestStagedFilesBehindALinkedDirectoryAreRefused(t *testing.T) {
	dir := canonical(t, t.TempDir())
	root := filepath.Join(dir, "root")
	writeFile(t, filepath.Join(root, "real", "deep", "f.txt"), "f\n")
	writeFile(t, filepath.Join(dir, "outside", "deep", "f.txt"), "secret\n")
	if err := os.Symlink(filepath.Join(dir, "outside"), filepath.Join(root, "real", "link")); err != nil {
		t.Skipf("cannot create a symbolic link: %v", err)
	}
	accepted := stagedEntry + "top.txt\x00" + stagedEntry + "real/deep/f.txt\x00" + stagedEntry + "real/link\x00" + stagedEntry + "gone/f.txt\x00"
	if err := rejectFilesBehindLinks(root, []byte(accepted)); err != nil {
		t.Fatal(err)
	}
	wantCode(t, rejectFilesBehindLinks(root, []byte(accepted+stagedEntry+"real/link/deep/f.txt\x00")), CodeSnapshot)
}
