package worktree

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/testenv"
)

func TestParseMountTable(t *testing.T) {
	line := func(root, point string) string {
		return "56 28 254:0 " + root + " " + point + " rw,relatime shared:1 master:2 - ext4 /dev/vda rw\n"
	}
	for _, tc := range []struct {
		name, table string
		want        []string // nil: refused
	}{
		{"plain", line("/", "/") + line("/a", "/w/b"), []string{"/", "/w/b"}},
		{"no newline at the end", strings.TrimSuffix(line("/", "/w"), "\n"), []string{"/w"}},
		{"escapes", line("/", `/w/a\040b\011c\012d\134040e\377`), []string{"/w/a b\tc\nd\\040e\xff"}},
		{"stacked", line("/a", "/w") + line("/b", "/w"), []string{"/w", "/w"}},
		{"deleted source and point", line("/a//deleted", "/w/b//deleted"), []string{"/w/b//deleted"}},
		{"no optional fields, empty source", "22 28 0:21 / /proc rw - proc  rw\n", []string{"/proc"}},
		{"separator inside a path", line("/", `/w/a\040-\040b`), []string{"/w/a - b"}},
		{"empty", "", nil},
		{"blank line", line("/", "/") + "\n", nil},
		{"truncated line", line("/", "/") + "57 28 254:0 / /w/lon", nil},
		{"too few fields", "56 28 254:0 / /w - ext4 /dev/vda rw\n", nil},
		{"relative mount point", line("/", "w"), nil},
		{"short escape", line("/", `/w\04`), nil},
		{"escape that is not octal", line("/", `/w\09x`), nil},
		{"escape above a byte", line("/", `/w\777`), nil},
		{"one endless line", strings.Repeat("x", maxMountLine+1), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseMountTable(strings.NewReader(tc.table), maxMountTable)
			if (err != nil) != (tc.want == nil) || !slices.Equal(got, tc.want) {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestParseMountTableRefusesMoreThanItsLimit(t *testing.T) {
	const table = "22 28 0:21 / /proc rw - proc proc rw\n"
	if _, err := parseMountTable(strings.NewReader(table), int64(len(table))); err != nil {
		t.Fatal(err)
	}
	if points, err := parseMountTable(strings.NewReader(table+table), int64(len(table))); err == nil {
		t.Fatalf("a cut table was accepted: %q", points)
	}
}

// Real bind mounts from the same file system, which have the device number of
// the worktree. Only throwaway directories of this test are mounted.
func TestRemoveNeverDeletesFilesBehindABindMount(t *testing.T) {
	testenv.RequireBindMounts(t)
	for name, relative := range map[string]string{
		"directory":              "sub/dir",
		"name with odd bytes":    "sub/a b\\\n\x1b",
		"over the worktree root": ".",
		"in the git directory":   "METADATA",
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			precious := t.TempDir()
			writeFile(t, filepath.Join(precious, "deep", "f"), "keep me\n")
			h := f.create(t, nodeA)
			target := filepath.Join(h.Path(), relative)
			if relative == "METADATA" {
				target = filepath.Join(f.src, ".git", "worktrees", filepath.Base(h.Path()), "cache")
			}
			if err := os.MkdirAll(target, 0o755); err != nil {
				t.Fatal(err)
			}
			// Git deletes in a mounted root only when it looks like the worktree.
			writeFile(t, filepath.Join(precious, ".git"), string(h.pointer))
			testenv.BindMount(t, precious, target)
			err := f.mgr.Remove(context.Background(), h)
			if got, readErr := os.ReadFile(filepath.Join(precious, "deep", "f")); readErr != nil || string(got) != "keep me\n" {
				t.Errorf("the file behind the mount is lost: %q, %v (Remove: %v)", got, readErr, err)
			}
			if refused := wantCode(t, err, CodeMounted); !strings.Contains(refused.Message, nameMounts([]string{target})) {
				t.Fatalf("the mount is not named: %s", refused.Message)
			}
		})
	}
}

func TestRemoveNeverDeletesAFileBehindABindMount(t *testing.T) {
	testenv.RequireBindMounts(t)
	f := newFixture(t)
	precious := filepath.Join(t.TempDir(), "f")
	writeFile(t, precious, "keep me\n")
	h := f.create(t, nodeA)
	testenv.BindMount(t, precious, filepath.Join(h.Path(), "a.txt"))
	wantCode(t, f.mgr.Remove(context.Background(), h), CodeMounted)
}

// A worktree root on a mount of its own, like a tmpfs /tmp, is normal.
func TestRemoveAcceptsAWorktreeRootThatIsAMount(t *testing.T) {
	testenv.RequireBindMounts(t)
	f := newFixture(t)
	testenv.BindMount(t, t.TempDir(), f.root)
	if err := os.Chmod(f.root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := f.mgr.Remove(context.Background(), f.create(t, nodeA)); err != nil {
		t.Fatal(err)
	}
}

// Git drops the registration of a worktree before it reports a busy directory,
// so after unmounting only a deletion by hand is left.
func TestRemoveAdviceFitsAWorktreeGitAlreadyForgot(t *testing.T) {
	testenv.RequireBindMounts(t)
	f := newFixture(t)
	h := f.create(t, nodeA)
	target := filepath.Join(h.Path(), "late")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	testenv.BindMount(t, t.TempDir(), target)
	f.mountedAfter(2, readMountPoints)
	requireLeftoverAdvice(t, wantCode(t, f.mgr.Remove(context.Background(), h), CodeMounted))
	if list := gitIn(t, f.src, "worktree", "list"); strings.Contains(list, h.Path()) {
		t.Fatalf("still registered: %s", list)
	}
}

// Linux only: on macOS mountedIn deliberately ignores letter case and the parents of
// the root, so there /x/w/t and /w/T count as inside.
func TestMountedInComparesTheWholePath(t *testing.T) {
	for point, want := range map[string]bool{"/w/t": true, "/w/t/b": true, "/x/w/t": false, "/w/T": false, "/w/tt": false, "/w": false} {
		if got := mountedIn("/w/t", point); got != want {
			t.Errorf("mountedIn(%q) = %t", point, got)
		}
	}
}
