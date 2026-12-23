package testenv

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
)

// RequireBindMounts skips t when this process may not bind-mount, which needs
// CAP_SYS_ADMIN. It tries it on two empty directories.
func RequireBindMounts(t testing.TB) {
	t.Helper()
	target := t.TempDir()
	if err := syscall.Mount(t.TempDir(), target, "", syscall.MS_BIND, ""); err != nil {
		t.Skipf("bind mounts are not permitted here: %v", err)
	}
	unmount(t, target)
}

// BindMount mounts source over target until the test ends. Source must be a
// throwaway directory of the test: a bug under test may delete what is in it. It
// is safe to call from another goroutine.
func BindMount(t testing.TB, source, target string) {
	t.Helper()
	t.Cleanup(func() { unmount(t, target) })
	if err := syscall.Mount(source, target, "", syscall.MS_BIND, ""); err != nil {
		t.Errorf("mounting over %s: %v", target, err)
	}
}

// UnmountAtCleanup unmounts everything mounted on the directories that match
// pattern when the test ends, before temporary directories created earlier are
// deleted.
func UnmountAtCleanup(t testing.TB, pattern string) {
	t.Helper()
	t.Cleanup(func() {
		targets, err := filepath.Glob(pattern)
		if err != nil {
			t.Error(err)
		}
		for _, target := range targets {
			unmount(t, target)
		}
	})
}

// unmount detaches every mount on target, also a busy one, so that nothing can
// be deleted through it afterwards.
func unmount(t testing.TB, target string) {
	t.Helper()
	for {
		err := syscall.Unmount(target, syscall.MNT_DETACH)
		if errors.Is(err, syscall.EINVAL) { // not a mount point (any more)
			return
		}
		if err != nil {
			t.Errorf("unmounting %s: %v", target, err)
			return
		}
	}
}
