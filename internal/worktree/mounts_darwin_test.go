package worktree

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestMountedInIgnoresHowTheParentsAreSpelled(t *testing.T) {
	const root = "/Users/me/Caf\u00e9/tarmind-1f-2e"
	for point, want := range map[string]bool{
		root:                                     true,
		root + "/sub":                            true,
		"/users/ME/Cafe\u0301/tarmind-1F-2E/sub": true,
		"/System/Volumes/Data/Users/me/Cafe\u0301/tarmind-1f-2e": true,
		root + "0":            false,
		"/Users/me/Caf\u00e9": false,
		"/":                   false,
	} {
		if got := mountedIn(root, point); got != want {
			t.Errorf("mountedIn(%q) = %t", point, got)
		}
	}
}

// Real disk images, which an ordinary user can attach, so nothing here skips
// (#703). Each image is empty and belongs to its subtest.
func TestRemoveNeverDeletesFilesBehindADiskImage(t *testing.T) {
	for name, place := range map[string]func(f fixture, h *Handle) string{
		"directory":              func(_ fixture, h *Handle) string { return filepath.Join(h.Path(), "sub", "dir") },
		"over the worktree root": func(_ fixture, h *Handle) string { return h.Path() },
		"in the git directory":   func(f fixture, h *Handle) string { return filepath.Join(metadataOf(f, h), "cache") },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			h := f.create(t, nodeA)
			requireKeptBehindImage(t, f, h, place(f, h))
		})
	}
}

// requireKeptBehindImage attaches a disk image over target and asserts that Remove
// refuses, names the mount and leaves the file on it alone, and that it removes
// the worktree once the image is detached.
func requireKeptBehindImage(t *testing.T, f fixture, h *Handle, target string) {
	t.Helper()
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	attachImage(t, target)
	precious := filepath.Join(target, "deep", "f")
	writeFile(t, precious, "keep me\n")
	// Git deletes in a mounted root only when it looks like the worktree.
	writeFile(t, filepath.Join(target, ".git"), string(h.pointer))

	err := f.mgr.Remove(context.Background(), h)
	if got, readErr := os.ReadFile(precious); readErr != nil || string(got) != "keep me\n" {
		t.Errorf("the file behind the mount is lost: %q, %v (Remove: %v)", got, readErr, err)
	}
	if refused := wantCode(t, err, CodeMounted); !strings.Contains(refused.Message, nameMounts([]string{target})) {
		t.Fatalf("the mount is not named: %s", refused.Message)
	}

	detachImage(t, target)
	if err := f.mgr.Remove(context.Background(), h); err != nil {
		t.Fatalf("removal after detaching: %v", err)
	}
	if _, err := os.Stat(h.Path()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the worktree is still there: %v", err)
	}
}

// attachImage mounts a new, empty disk image over target until the test ends.
// target must be in a temporary directory of t that exists already: cleanups run
// in reverse order, so the image is detached before that directory is deleted.
func attachImage(t *testing.T, target string) {
	t.Helper()
	image := filepath.Join(t.TempDir(), "image.dmg")
	runHdiutil(t, "create", "-size", "2m", "-fs", "HFS+", "-layout", "NONE", "-volname", "tarmind-test", image)
	t.Cleanup(func() { detachImage(t, target) }) // first: a failed attach may have mounted
	runHdiutil(t, "attach", "-nobrowse", "-noautoopen", "-noverify", "-mountpoint", target, image)
	if !isMounted(t, target) {
		t.Fatalf("no image is mounted over %s", target)
	}
}

// detachImage detaches the image mounted over target. Without one it does nothing,
// so that hdiutil never gets a path on another volume.
func detachImage(t *testing.T, target string) {
	t.Helper()
	if isMounted(t, target) {
		runHdiutil(t, "detach", "-force", target)
	}
}

// isMounted asks for the file system of target itself, independently of the mount
// table that the code under test reads.
func isMounted(t *testing.T, target string) bool {
	t.Helper()
	var stat unix.Statfs_t
	err := unix.Statfs(target, &stat)
	if errors.Is(err, unix.ENOENT) { // removed with the worktree
		return false
	}
	if err != nil {
		t.Fatalf("file system of %s: %v", target, err)
	}
	return unix.ByteSliceToString(stat.Mntonname[:]) == target
}

// runHdiutil fails t when hdiutil fails or takes longer than a minute.
func runHdiutil(t *testing.T, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/hdiutil", args...)
	cmd.WaitDelay = time.Second // a helper process may keep the output open
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("hdiutil %s: %v\n%s", args[0], err, out)
	}
}
