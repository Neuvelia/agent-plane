package worktree

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// hostPaths returns slash paths in the form of this system, the one the check
// compares: on Windows a mount point has backslashes too.
func hostPaths(paths ...string) []string {
	native := make([]string, len(paths))
	for i, path := range paths {
		native[i] = filepath.FromSlash(path)
	}
	return native
}

func (f fixture) mounted(points ...string) {
	f.mgr.mountPoints = func() ([]string, error) { return points, nil }
}

// mountedAfter answers the first reads with an empty worktree, the rest with late.
func (f fixture) mountedAfter(reads int, late func() ([]string, error)) {
	f.mgr.mountPoints = func() ([]string, error) {
		if reads--; reads >= 0 {
			return []string{"/"}, nil
		}
		return late()
	}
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
		"over the root":        ".",
		"in a directory":       "/sub/dir",
		"over a file":          "/a.txt",
		"over the git file":    "/.git",
		"deleted":              "/sub//deleted",
		"git directory":        "META",
		"in the git directory": "META/cache",
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			h := f.create(t, nodeA)
			point := strings.TrimSuffix(h.Path()+below, ".")
			if metadata, found := strings.CutPrefix(below, "META"); found {
				point = filepath.Join(f.src, ".git", "worktrees", filepath.Base(h.Path())) + metadata
			}
			point = filepath.FromSlash(point)
			f.mounted("/", f.root, point)
			refused := wantCode(t, f.mgr.Remove(context.Background(), h), CodeMounted)
			if !strings.Contains(refused.CleanupAdvice(), nameMounts([]string{point})) {
				t.Fatalf("the mount is not named: %s", refused.Message)
			}
			requireKept(t, f, h)
		})
	}
}

func TestRemoveIgnoresMountsOutsideTheWorktree(t *testing.T) {
	f := newFixture(t)
	h := f.create(t, nodeA)
	f.mounted("/", filepath.Dir(f.root), f.root, h.Path()+"-other", filepath.Join(h.Path()+"-other", "sub"), f.src, filepath.Join(f.src, ".git"), h.metadata+"1")
	if err := f.mgr.Remove(context.Background(), h); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveRefusesWhenMountsCannotBeListed(t *testing.T) {
	f := newFixture(t)
	h := f.create(t, nodeA)
	for reason, cause := range map[string]error{
		"does not exist":        &fs.PathError{Op: "open", Path: "/proc/self/mountinfo", Err: fs.ErrNotExist},
		"is not permitted":      &fs.PathError{Op: "open", Path: "/proc/self/mountinfo", Err: fs.ErrPermission},
		"an unknown format":     fmt.Errorf("line 3: %w", errMountFormat),
		"is too large":          errMountSize,
		"is empty":              errMountEmpty,
		"mounts cannot be read": errors.New("secret detail"),
	} {
		f.mgr.mountPoints = func() ([]string, error) { return nil, cause }
		err := f.mgr.Remove(context.Background(), h)
		refused := wantCode(t, err, CodeMountTable)
		if !strings.Contains(refused.CleanupAdvice(), reason) || strings.Contains(refused.Message, "secret") || !errors.Is(err, cause) {
			t.Fatalf("want %q: %v", reason, err)
		}
	}
	requireKept(t, f, h)
}

// A dead FUSE or network mount over the root cannot be resolved, like a replaced
// root, and touching it may block.
func TestRemoveNamesAMountOverARootThatNoLongerResolves(t *testing.T) {
	f := newFixture(t)
	h := f.create(t, nodeA)
	swap(t, h.Path(), f.src)
	f.mounted("/", h.Path())
	wantCode(t, f.mgr.Remove(context.Background(), h), CodeMounted)
}

// A mount can appear while the root is being checked.
func TestRemoveChecksMountsAgainDirectlyBeforeGit(t *testing.T) {
	f := newFixture(t)
	h := f.create(t, nodeA)
	f.mountedAfter(1, func() ([]string, error) { return []string{filepath.Join(h.Path(), "late")}, nil })
	wantCode(t, f.mgr.Remove(context.Background(), h), CodeMounted)
	requireKept(t, f, h)
}

func TestMetadataDirFollowsARelativeGitFile(t *testing.T) {
	f := newFixture(t)
	h := f.create(t, nodeA)
	relative, err := filepath.Rel(h.Path(), h.metadata)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := metadataDir(h.Path(), []byte("gitdir: "+filepath.ToSlash(relative)+"\n")); err != nil || got != h.metadata {
		t.Fatalf("got %q, %v; want %q", got, err, h.metadata)
	}
	if got, err := metadataDir(h.Path(), []byte("something else\n")); err == nil {
		t.Fatalf("accepted %q", got)
	}
}

// The general advice after a failed removal is to delete the worktree by force,
// which would delete through a mount that appeared after the check.
func TestRemoveNamesAMountThatAppearsDuringTheRemoval(t *testing.T) {
	f := newFixture(t)
	h := f.create(t, nodeA)
	remove(t, filepath.Join(f.src, ".git")) // makes Git fail
	f.mountedAfter(2, func() ([]string, error) { return []string{"/", filepath.Join(h.Path(), "late")}, nil })
	refused := wantCode(t, f.mgr.Remove(context.Background(), h), CodeMounted)
	if !strings.Contains(refused.Message, nameMounts([]string{filepath.Join(h.Path(), "late")})) {
		t.Fatalf("the mount is not named: %s", refused.Message)
	}
	requireLeftoverAdvice(t, refused)
}

func TestRemoveDoesNotAdviseForceWhenMountsCanNoLongerBeListed(t *testing.T) {
	f := newFixture(t)
	h := f.create(t, nodeA)
	remove(t, filepath.Join(f.src, ".git"))
	f.mountedAfter(2, func() ([]string, error) { return nil, errMountFormat })
	refused := wantCode(t, f.mgr.Remove(context.Background(), h), CodeMountTable)
	if !strings.Contains(refused.Message, string(errMountFormat)) {
		t.Fatalf("no reason: %s", refused.Message)
	}
	requireLeftoverAdvice(t, refused)
}

// requireLeftoverAdvice asserts the advice after a removal that began: files may
// be lost, Git's failure is kept, and Git may no longer know the worktree.
func requireLeftoverAdvice(t *testing.T, refused *Error) {
	t.Helper()
	var git *gitstate.RunError
	if !asRunError(refused, &git) {
		t.Fatalf("Git's failure is lost: %v", refused.Unwrap())
	}
	if text := refused.CleanupAdvice(); !strings.Contains(text, "may already be deleted") || !strings.HasSuffix(text, leftoverAdvice) {
		t.Fatalf("advice %q", text)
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
	points := hostPaths("/", "/w", "/w/t/a", "/w/tt", "/g/t/c", "/w/t", "/w/t/b", "/w/t/b")
	got := mountsInside(points, hostPaths("/w/t", "/g/t")...)
	if want := hostPaths("/w/t/b", "/w/t/b", "/w/t", "/g/t/c", "/w/t/a"); !slices.Equal(got, want) {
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
	for _, advice := range []string{unmountAdvice, unlistedAdvice} {
		if strings.Contains(advice, "delete") || !strings.HasSuffix(advice, "nmount it, and only then ") && !strings.HasSuffix(advice, "nothing is left, and only then ") {
			t.Fatalf("the deletion does not come last: %s", advice)
		}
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
