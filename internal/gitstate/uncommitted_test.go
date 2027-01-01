//go:build linux || darwin

package gitstate_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// roadmap: F3.8-AC11
func TestUncommittedListsWhatHeadDoesNotHold(t *testing.T) {
	root, _ := leftoverRepo(t)
	write := func(name, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(root, filepath.Dir(name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"clean", "edited", "staged", "gone", "locked"} {
		write(name, name+"\n")
	}
	write(".gitignore", "*.env\nbuild/\n")
	leftoverGitRun(t, root, "add", "-A")
	leftoverGitRun(t, root, "commit", "-qm", "files")
	write("edited", "other\n")
	write("staged", "other\n")
	leftoverGitRun(t, root, "add", "staged")
	write("staged", "staged\n") // only the index differs
	write("new", "new\n")
	write("local.env", "x\n")
	write("build/out/deep", "x\n")
	if err := os.Remove(filepath.Join(root, "gone")); err != nil {
		t.Fatal(err)
	}
	// A file that cannot be read is listed for the reader to refuse. Git does
	// not list an untracked FIFO, which holds no content.
	if err := os.Chmod(filepath.Join(root, "locked"), 0); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(root, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	files, err := gitstate.Uncommitted(context.Background(), root, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"edited", "new", "staged"}
	if os.Geteuid() != 0 {
		want = []string{"edited", "locked", "new", "staged"}
	}
	got := slices.DeleteFunc(slices.Clone(files.Paths), func(p string) bool { return p == "pipe" })
	if !slices.Equal(got, want) {
		t.Fatalf("paths %v, want %v", files.Paths, want)
	}
	if !slices.Equal(files.Ignored, []string{"build/out/deep", "local.env"}) {
		t.Fatalf("ignored %v", files.Ignored)
	}
}

// roadmap: F3.8-AC11
func TestUncommittedNeedsAWorkTreeRoot(t *testing.T) {
	root, _ := leftoverRepo(t)
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{sub, t.TempDir()} {
		if _, err := gitstate.Uncommitted(context.Background(), dir, ""); err == nil {
			t.Fatalf("%s: want an error", dir)
		}
	}
}

// Git skips a folder it cannot open, warns and exits zero.
//
// roadmap: F3.8-AC11
func TestUncommittedReportsAFolderItCannotOpen(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens every folder")
	}
	for name, folder := range map[string]string{"untracked": "new", "ignored": "out.log"} {
		t.Run(name, func(t *testing.T) {
			root, _ := leftoverRepo(t)
			writeFile(t, root, folder+"/inside", "x\n")
			before, err := gitstate.Uncommitted(context.Background(), root, "")
			if err != nil || before.Unlisted {
				t.Fatalf("an open folder: unlisted %t, %v", before.Unlisted, err)
			}
			dir := filepath.Join(root, folder)
			if err := os.Chmod(dir, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
			files, err := gitstate.Uncommitted(context.Background(), root, "")
			if err != nil || !files.Unlisted || files.Warned {
				t.Fatalf("unlisted %t, %v", files.Unlisted, err)
			}
		})
	}
}

// A HEAD that is not the compared commit is reported, and so is an index entry
// that the file does not hold.
//
// roadmap: F3.8-AC11
func TestUncommittedReportsWhatTheFilesDoNotShow(t *testing.T) {
	root, start := leftoverRepo(t)
	writeFile(t, root, "committed", "x\n")
	leftoverGitRun(t, root, "add", "committed")
	leftoverGitRun(t, root, "commit", "-qm", "later")
	writeFile(t, root, "out.go", "staged\n")
	leftoverGitRun(t, root, "add", "out.go")
	writeFile(t, root, "out.go", "out")
	files, err := gitstate.Uncommitted(context.Background(), root, start)
	if err != nil {
		t.Fatal(err)
	}
	if !files.Moved || files.Staged != 1 || !slices.Equal(files.Paths, []string{"committed", "out.go"}) {
		t.Fatalf("%+v", files)
	}
}

// Git warns about a .gitignore that is a link and still lists every file.
//
// roadmap: F3.8-AC11
func TestUncommittedKeepsAnotherWarningApart(t *testing.T) {
	root, _ := leftoverRepo(t)
	writeFile(t, root, "linked/inside", "x\n")
	if err := os.Symlink("nowhere", filepath.Join(root, "linked", ".gitignore")); err != nil {
		t.Skip("no symbolic links here")
	}
	files, err := gitstate.Uncommitted(context.Background(), root, "")
	if err != nil || files.Unlisted || !files.Warned || !slices.Contains(files.Paths, "linked/inside") {
		t.Fatalf("%+v, %v", files, err)
	}
}

// Git compares content as it would store it. Text that such a conversion hides
// is listed; what a plain checkout writes is not.
//
// roadmap: F3.8-AC11
func TestUncommittedListsTextThatAConversionHides(t *testing.T) {
	root, _ := leftoverRepo(t)
	writeFile(t, root, ".gitattributes", "*.id ident\n*.crlf text eol=crlf\nboth.* ident text eol=crlf\n*.u16 working-tree-encoding=UTF-16LE\n")
	writeFile(t, root, "key.id", "a\n$Id$\n")
	writeFile(t, root, "checkout.id", "b\n$Id$\n")
	writeFile(t, root, "carriage.id", "c\r\n$Id$\r\n") // stored with its CRLF
	writeFile(t, root, "lines.crlf", "a\nb\n")
	writeFile(t, root, "both.txt", "d\n$Id$\n")
	writeFile(t, root, "both.key", "e\n$Id$\n")
	writeFile(t, root, "key.u16", "tk-sixteen-bytes")
	leftoverGitRun(t, root, "add", "-A")
	leftoverGitRun(t, root, "commit", "-qm", "files")
	for _, name := range []string{"checkout.id", "carriage.id", "lines.crlf", "both.txt"} {
		if err := os.Remove(filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
		stored := leftoverGitRun(t, root, "cat-file", "blob", "HEAD:"+name)
		leftoverGitRun(t, root, "checkout", "--", name)
		if raw, err := os.ReadFile(filepath.Join(root, name)); err != nil || strings.TrimSpace(string(raw)) == stored {
			t.Fatalf("%s: the checkout converted nothing: %q, %v", name, raw, err)
		}
	}
	writeFile(t, root, "key.id", "a\n$Id: tk-hidden $\n")
	writeFile(t, root, "both.key", "e\r\n$Id: tk-hidden $\r\n")
	if status := leftoverGitRun(t, root, "diff", "--name-only"); status != "" {
		t.Fatalf("Git itself sees a change in %q", status)
	}
	files, err := gitstate.Uncommitted(context.Background(), root, "")
	if err != nil || !slices.Equal(files.Paths, []string{"both.key", "key.id", "key.u16"}) {
		t.Fatalf("%+v, %v", files, err)
	}
}

// A filter can hide text as well. It is not run, so its file is listed.
//
// roadmap: F3.8-AC11
func TestUncommittedListsAFileOfAFilterDriver(t *testing.T) {
	root, _ := leftoverRepo(t)
	writeFile(t, root, ".gitattributes", "*.f filter=drop\n")
	writeFile(t, root, "x.f", "x\n")
	leftoverGitRun(t, root, "add", "-A")
	leftoverGitRun(t, root, "commit", "-qm", "files")
	leftoverGitRun(t, root, "config", "filter.drop.clean", "echo x")
	writeFile(t, root, "x.f", "tk-hidden\n")
	files, err := gitstate.Uncommitted(context.Background(), root, "")
	if err != nil || !slices.Equal(files.Paths, []string{"x.f"}) {
		t.Fatalf("%+v, %v", files, err)
	}
}
