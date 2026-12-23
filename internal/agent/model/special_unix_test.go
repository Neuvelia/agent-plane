//go:build unix

package model

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestNamedPipeIsNotAFile(t *testing.T) {
	root := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(root, "pipe"), 0o644); err != nil {
		t.Skipf("named pipes cannot be created here: %v", err)
	}
	_, err := Apply(root, []string{"pipe"}, edit("pipe", "x\n", "y\n"))
	if got := rejected(t, err); got.Kind != KindOutOfScope || got.Reason != reasonNotRegular || !got.FromWorkspace() {
		t.Fatal(got)
	}
}

func TestNewFileHonoursTheUmask(t *testing.T) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	root := t.TempDir()
	if _, err := Apply(root, []string{"new"}, create("new", "x\n")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(root, "new"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v (%v), want 0600", info.Mode().Perm(), err)
	}
}
