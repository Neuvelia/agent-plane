package worktree

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// newDirectorySource is a committed repository with sub/dir, tracked symlinks
// that lead to every place a cwd could escape to, and an untracked directory.
func newDirectorySource(t *testing.T) Source {
	t.Helper()
	root := newSource(t)
	writeFile(t, filepath.Join(root, "sub", "dir", "keep.txt"), "keep\n")
	for name, target := range map[string]string{
		"inside":   "sub/dir",
		"absolute": filepath.Join(root, "sub"),
		"parent":   "..",
		"outside":  filepath.Dir(root),
		"dangling": "nowhere",
	} {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, root, "add", ".")
	gitIn(t, root, "commit", "-q", "-m", "directories")
	writeFile(t, filepath.Join(root, "untracked", "x.txt"), "x\n")
	return Source{Root: root, BaseSHA: gitIn(t, root, "rev-parse", "HEAD")}
}

// roadmap: F3.1c-AC5
func TestDirectoryMapsOnlyDirectoriesOfTheBaseCommit(t *testing.T) {
	src := newDirectorySource(t)
	alias := filepath.Join(filepath.Dir(src.Root), "alias")
	if err := os.Symlink(src.Root, alias); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join("sub", "dir")
	// Windows drops "link/.." from a path before it looks at the link.
	afterLink := "sub"
	if runtime.GOOS == "windows" {
		afterLink = "."
	}
	for _, tc := range []struct{ name, cwd, want, refusal string }{
		{name: "absent", cwd: "", want: "."},
		{name: "root", cwd: src.Root, want: "."},
		{name: "relative", cwd: "sub/dir", want: sub},
		{name: "relative with dots", cwd: "./sub/../sub/dir/", want: sub},
		{name: "absolute", cwd: filepath.Join(src.Root, "sub", "dir"), want: sub},
		{name: "through an outside alias", cwd: filepath.Join(alias, "sub"), want: "sub"},
		{name: "tracked link inside", cwd: "inside", want: sub},
		{name: "link to an absolute source path", cwd: "absolute", want: "sub"},
		{name: "dots after a link end up where the system does", cwd: "inside/..", want: afterLink},
		{name: "parent", cwd: "..", refusal: "outside the source repository"},
		{name: "nested parent", cwd: "sub/../../", refusal: "outside the source repository"},
		{name: "outside", cwd: filepath.Dir(src.Root), refusal: "outside the source repository"},
		{name: "link to the parent", cwd: "parent", refusal: "outside the source repository"},
		{name: "link outside", cwd: "outside", refusal: "outside the source repository"},
		{name: "dangling link", cwd: "dangling", refusal: "does not exist"},
		{name: "missing", cwd: "sub/none", refusal: "does not exist"},
		{name: "NUL", cwd: "sub\x00dir", refusal: "does not exist"},
		{name: "untracked", cwd: "untracked", refusal: "not part of the base commit"},
		{name: "a file", cwd: "a.txt", refusal: "not part of the base commit"},
		{name: "git metadata", cwd: ".git", refusal: "not part of the base commit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Directory(context.Background(), src, tc.cwd)
			if tc.refusal == "" {
				if err != nil || got != tc.want {
					t.Fatalf("Directory = %q, %v; want %q", got, err, tc.want)
				}
				return
			}
			if refused := wantCode(t, err, CodeDirectory); !strings.Contains(refused.Message, tc.refusal) {
				t.Fatalf("message %q does not mention %q", refused.Message, tc.refusal)
			}
		})
	}
}

func TestDirectoryRefusesASiblingThatSharesTheRootPrefix(t *testing.T) {
	src := newDirectorySource(t)
	sibling := src.Root + "2"
	if err := os.Mkdir(sibling, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := Directory(context.Background(), src, sibling)
	wantCode(t, err, CodeDirectory)
}

func TestRepositoryFindsTheWorktreeThatHoldsTheDirectory(t *testing.T) {
	src := newDirectorySource(t)
	for _, cwd := range []string{src.Root, filepath.Join(src.Root, "sub", "dir"), filepath.Join(src.Root, "inside")} {
		if got, err := Repository(context.Background(), cwd); err != nil || got != src.Root {
			t.Fatalf("Repository(%q) = %q, %v; want %q", cwd, got, err, src.Root)
		}
	}
	_, err := Repository(context.Background(), filepath.Dir(src.Root))
	wantCode(t, err, CodeWorkspace)
	_, err = Repository(context.Background(), filepath.Join(src.Root, "none"))
	wantCode(t, err, CodeDirectory)
}

func TestRepositoryOfARelativeDirectoryIsTheRunnersOwn(t *testing.T) {
	src := newDirectorySource(t)
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(filepath.Join(src.Root, "sub")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(previous); err != nil {
			t.Error(err)
		}
	})
	for _, cwd := range []string{"", "sub/dir", "../elsewhere"} {
		if got, err := Repository(context.Background(), cwd); err != nil || got != src.Root {
			t.Fatalf("Repository(%q) = %q, %v; want %q", cwd, got, err, src.Root)
		}
	}
}

// roadmap: F3.1c-AC10
func TestShellIsolationIsRefusedOutsideLinuxAndDarwin(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		if err := requireShellPlatform(goos); err != nil {
			t.Fatalf("%s refused: %v", goos, err)
		}
	}
	for _, goos := range []string{"windows", "freebsd"} {
		if refused := wantCode(t, requireShellPlatform(goos), CodePlatform); !strings.Contains(refused.Message, "Darwin or Linux") {
			t.Fatalf("%s: message %q", goos, refused.Message)
		}
	}
}
