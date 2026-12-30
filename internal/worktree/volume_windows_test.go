package worktree

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsVolumeRules(t *testing.T) {
	for _, kind := range []uint32{windows.DRIVE_REMOTE, windows.DRIVE_UNKNOWN, windows.DRIVE_NO_ROOT_DIR} {
		if localDrive(kind) {
			t.Errorf("accepted drive type %d", kind)
		}
	}
	for name, accepted := range map[string]bool{"NTFS": true, "REFS": true, "ReFS": true, "FAT32": false, "exFAT": false, "": false} {
		if supportedFilesystem(name) != accepted {
			t.Errorf("wrong result for filesystem %q", name)
		}
	}
}

func TestWindowsVolumeChecksUseExistingCanonicalAncestors(t *testing.T) {
	source := newSource(t)
	parent := canonical(t, t.TempDir())
	junction := filepath.Join(filepath.Dir(source), "junction")
	makeJunction(t, junction, parent)
	root := filepath.Join(junction, "missing", "wt")
	if _, err := Preflight(t.Context(), source, root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(parent, "missing")); !os.IsNotExist(err) {
		t.Fatalf("preflight must leave missing directories absent: %v", err)
	}
	for rejected, code := range map[string]Code{source: CodeWorkspace, parent: CodeWorktreeRoot} {
		_, err := checkWorktreeRoot(source, root, func(path string) error {
			if path == rejected {
				return errUnsupportedVolume
			}
			return nil
		})
		wantCode(t, err, code)
		if !errors.Is(err, errUnsupportedVolume) {
			t.Fatalf("lost volume failure: %v", err)
		}
	}
}
