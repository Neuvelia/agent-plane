package worktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func (f fixture) mounted(points ...string) {
	f.mgr.mountPoints = func() ([]string, error) { return points, nil }
}

// requireKept asserts that h is complete and can still be removed later.
func requireKept(t *testing.T, f fixture, h *Handle) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(h.Path(), "a.txt")); err != nil {
		t.Fatalf("the worktree was not kept: %v", err)
	}
	f.mounted()
	if err := f.mgr.Remove(context.Background(), h); err != nil {
		t.Fatalf("removal after unmounting: %v", err)
	}
	if _, err := os.Stat(h.Path()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the worktree is still there: %v", err)
	}
}

func TestRemoveRefusesAWorktreeWithAMount(t *testing.T) {
	for name, below := range map[string]string{
		"over the root":     "",
		"in a directory":    "/sub/dir",
		"over a file":       "/a.txt",
		"over the git file": "/.git",
		"deleted":           "/sub//deleted",
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			h := f.create(t, nodeA)
			f.mounted("/", f.root, h.Path()+below)
			refused := wantCode(t, f.mgr.Remove(context.Background(), h), CodeMounted)
			if !strings.Contains(refused.CleanupAdvice(), nameMounts([]string{h.Path() + below})) {
				t.Fatalf("the mount is not named: %s", refused.Message)
			}
			requireKept(t, f, h)
		})
	}
}

func TestRemoveIgnoresMountsOutsideTheWorktree(t *testing.T) {
	f := newFixture(t)
	h := f.create(t, nodeA)
	f.mounted("/", filepath.Dir(f.root), f.root, h.Path()+"-other", h.Path()+"-other/sub", f.src)
	if err := f.mgr.Remove(context.Background(), h); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveRefusesWhenMountsCannotBeListed(t *testing.T) {
	f := newFixture(t)
	h := f.create(t, nodeA)
	cause := errors.New("no table")
	f.mgr.mountPoints = func() ([]string, error) { return nil, cause }
	err := f.mgr.Remove(context.Background(), h)
	if refused := wantCode(t, err, CodeMountTable); refused.CleanupAdvice() == "" || !errors.Is(err, cause) {
		t.Fatalf("no advice or cause: %v", err)
	}
	requireKept(t, f, h)
}

// The general advice after a failed removal is to delete the worktree by force,
// which would delete through a mount that appeared after the check.
func TestRemoveNamesAMountThatAppearsDuringTheRemoval(t *testing.T) {
	f := newFixture(t)
	h := f.create(t, nodeA)
	remove(t, filepath.Join(f.src, ".git")) // makes Git fail
	calls := 0
	f.mgr.mountPoints = func() ([]string, error) {
		calls++
		if calls == 1 {
			return []string{"/"}, nil
		}
		return []string{"/", h.Path() + "/late"}, nil
	}
	refused := wantCode(t, f.mgr.Remove(context.Background(), h), CodeMounted)
	if !strings.Contains(refused.Message, "/late") || !strings.Contains(refused.Message, "may already be deleted") || refused.Unwrap() == nil {
		t.Fatalf("message %q, cause %v", refused.Message, refused.Unwrap())
	}
}

func TestRemoveKeepsTheGeneralAdviceWithoutAMount(t *testing.T) {
	f := newFixture(t)
	h := f.create(t, nodeA)
	remove(t, filepath.Join(f.src, ".git"))
	if failed := wantCode(t, f.mgr.Remove(context.Background(), h), CodeRemove); failed.CleanupAdvice() != "" {
		t.Fatalf("advice about mounts: %s", failed.CleanupAdvice())
	}
}

func TestMountsInsideListsTheLastMountedFirst(t *testing.T) {
	got := mountsInside("/w/t", []string{"/", "/w", "/w/t/a", "/w/tt", "/w/t", "/x/w/t", "/w/t/a"})
	if want := []string{"/w/t/a", "/w/t", "/w/t/a"}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestMountAdviceIsSafeToShow(t *testing.T) {
	points := []string{"/w/\x1b[2J\n$(reboot)\u202e"}
	for range maxNamedMounts + 1 {
		points = append(points, "/w/x")
	}
	text := nameMounts(points)
	if strings.ContainsAny(text, "\x1b\n\u202e") || !strings.HasSuffix(text, " and 2 more") {
		t.Fatalf("unsafe or unbounded: %q", text)
	}
	unmount, deletion := strings.Index(unmountAdvice, "umount"), strings.Index(unmountAdvice, "git worktree remove")
	if unmount < 0 || deletion < unmount {
		t.Fatalf("the advice deletes before it unmounts: %s", unmountAdvice)
	}
}

func TestReadMountPointsReadsThisSystemsTable(t *testing.T) {
	points, err := readMountPoints()
	if err != nil {
		t.Fatal(err)
	}
	if checked := runtime.GOOS == "linux" || runtime.GOOS == "darwin"; checked && !slices.ContainsFunc(points, filepath.IsAbs) {
		t.Fatalf("mount points %q", points)
	}
}
