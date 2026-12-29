package worktree

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// Delivered equals what Snapshot would deliver, whatever state an agent left
// the worktree and its index in (F3.9a T7).

type indexState struct {
	name string
	edit func(t *testing.T, dir string)
}

func put(path, content string) func(*testing.T, string) {
	return func(t *testing.T, dir string) { writeFile(t, filepath.Join(dir, path), content) }
}

func git(args ...string) func(*testing.T, string) {
	return func(t *testing.T, dir string) { gitIn(t, dir, args...) }
}

func steps(edits ...func(*testing.T, string)) func(*testing.T, string) {
	return func(t *testing.T, dir string) {
		for _, edit := range edits {
			edit(t, dir)
		}
	}
}

func unlink(path string) func(*testing.T, string) {
	return func(t *testing.T, dir string) {
		if err := os.Remove(filepath.Join(dir, path)); err != nil {
			t.Fatal(err)
		}
	}
}

func conflictedMergeBackToBase(t *testing.T, dir string) {
	base := gitIn(t, dir, "rev-parse", "HEAD")
	steps(put("a.txt", "theirs\n"), git("commit", "-am", "theirs"))(t, dir)
	theirs := gitIn(t, dir, "rev-parse", "HEAD")
	steps(git("reset", "-q", "--hard", base), put("a.txt", "ours\n"), git("commit", "-am", "ours"))(t, dir)
	cmd := gitCommand(t, dir, "merge", theirs)
	if err := cmd.Run(); err == nil {
		t.Fatal("the merge did not conflict")
	}
	put("a.txt", "a\n")(t, dir)
}

func indexStates() []indexState {
	states := []indexState{
		{"nothing", steps()},
		{"unstaged unchanged file", git("rm", "-q", "--cached", "a.txt")},
		{"mixed reset to the parent", git("reset", "-q", "HEAD~1")},
		{"empty index", git("read-tree", "--empty")},
		{"conflicted merge put back to the base", conflictedMergeBackToBase},
		{"staged then put back", steps(put("a.txt", "A\n"), git("add", "a.txt"), put("a.txt", "a\n"))},
		{"staged new file then removed", steps(put("new.txt", "n\n"), git("add", "new.txt"), unlink("new.txt"))},
		{"intent to add", steps(put("new.txt", "n\n"), git("add", "-N", "new.txt"))},
		{"assume unchanged", steps(git("update-index", "--assume-unchanged", "a.txt"), put("a.txt", "changed\n"))},
		{"skip worktree", steps(git("update-index", "--skip-worktree", "a.txt"), put("a.txt", "changed\n"))},
		{"force added ignored file", steps(put(".gitignore", "*.log\n"), put("x.log", "x\n"), git("add", "-f", "x.log"))},
		{"ignored file", steps(put(".gitignore", "*.log\n"), put("x.log", "x\n"))},
		{"excluded file", excluded},
		{"removed file", unlink("a.txt")},
		{"file turned into a directory", steps(unlink("a.txt"), put("a.txt/inner", "i\n"))},
		{"committed rename", steps(git("mv", "a.txt", "moved.txt"), git("commit", "-qm", "move"))},
		{"split index", steps(git("update-index", "--split-index"), put("a.txt", "changed\n"))},
		{"split index with many new files", steps(git("update-index", "--split-index"), put("n1", "1\n"), put("n2", "2\n"), put("n3", "3\n"))},
	}
	if runtime.GOOS != "windows" {
		states = append(states,
			indexState{"mode change", func(t *testing.T, dir string) {
				if err := os.Chmod(filepath.Join(dir, "a.txt"), 0o755); err != nil {
					t.Fatal(err)
				}
			}},
			indexState{"symlink", func(t *testing.T, dir string) {
				if err := os.Symlink("b.txt", filepath.Join(dir, "link")); err != nil {
					t.Fatal(err)
				}
			}})
	}
	return states
}

func excluded(t *testing.T, dir string) {
	exclude := gitIn(t, dir, "rev-parse", "--path-format=absolute", "--git-path", "info/exclude")
	writeFile(t, exclude, "secret.txt\n")
	put("secret.txt", "s\n")(t, dir)
}

// mainFixture and linkedFixture have a base commit with a parent; the source of
// the second is itself a linked worktree.
func mainFixture(t *testing.T) fixture { return fixtureAt(t, grown(t)) }

func linkedFixture(t *testing.T) fixture {
	t.Helper()
	main := grown(t)
	src := filepath.Join(filepath.Dir(main), "linked")
	gitIn(t, main, "worktree", "add", "-q", "--detach", src)
	return fixtureAt(t, canonical(t, src))
}

func grown(t *testing.T) string {
	t.Helper()
	src := newSource(t)
	steps(put("added.txt", "added\n"), git("add", "added.txt"), git("commit", "-qm", "second"))(t, src)
	return src
}

func fixtureAt(t *testing.T, src string) fixture {
	t.Helper()
	root := filepath.Join(filepath.Dir(src), "worktrees")
	pre, err := Preflight(context.Background(), src, root)
	if err != nil {
		t.Fatalf("preflight: %v", err)
	}
	mgr, err := NewManager(root)
	if err != nil {
		t.Fatalf("manager: %v", err)
	}
	return fixture{src: src, root: root, pre: pre, mgr: mgr}
}

// filesBelow lists every file below dir with its contents.
func filesBelow(t *testing.T, dir string) string {
	t.Helper()
	var listing strings.Builder
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		listing.WriteString(path + "\x00" + readFile(t, path) + "\x00")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return listing.String()
}

func requireSameAsSnapshot(t *testing.T, f fixture, state indexState) {
	t.Helper()
	ctx := context.Background()
	h, err := f.mgr.Create(ctx, f.pre, runID, nodeA)
	if err != nil {
		t.Fatal(err)
	}
	state.edit(t, h.Path())
	common := gitIn(t, f.src, "rev-parse", "--path-format=absolute", "--git-common-dir")
	metadata, objects := filesBelow(t, h.metadata), filesBelow(t, filepath.Join(common, "objects"))

	got, err := f.mgr.Delivered(ctx, h)
	if err != nil {
		t.Fatal(err)
	}
	if filesBelow(t, h.metadata) != metadata || filesBelow(t, filepath.Join(common, "objects")) != objects {
		t.Fatal("Delivered wrote into the worktree's metadata or the repository's objects")
	}
	ref, err := UnitRef(runID, "compared")
	if err != nil {
		t.Fatal(err)
	}
	snap, err := f.mgr.Snapshot(ctx, h, ref)
	if err != nil {
		t.Fatal(err)
	}
	listed := gitIn(t, f.src, "diff-tree", "--no-renames", "--name-only", "-r", f.pre.BaseSHA, snap.Commit)
	if want := strings.Fields(listed); !slices.Equal(got, want) {
		t.Fatalf("delivered = %q, a snapshot delivers %q", got, want)
	}
}

func TestDeliveredEqualsWhatSnapshotDelivers(t *testing.T) {
	sources := map[string]func(*testing.T) fixture{"main worktree": mainFixture, "linked worktree": linkedFixture}
	for source, fixtureOf := range sources {
		for _, state := range indexStates() {
			t.Run(source+"/"+state.name, func(t *testing.T) {
				requireSameAsSnapshot(t, fixtureOf(t), state)
			})
		}
		// The user's line endings (ADR-0082) must not make an untouched file
		// count as changed: with autocrlf=true the whole checkout has CRLF.
		for _, autoCRLF := range []string{"true", "input", "false"} {
			t.Run(source+"/autocrlf="+autoCRLF, func(t *testing.T) {
				requireSameAsSnapshot(t, withLineEndings(t, fixtureOf(t), autoCRLF), indexState{edit: put("new.txt", "x\r\ny\r\n")})
			})
		}
	}
}

func withLineEndings(t *testing.T, f fixture, autoCRLF string) fixture {
	t.Helper()
	endings, err := gitstate.NewLineEndings(autoCRLF, "")
	if err != nil {
		t.Fatal(err)
	}
	f.pre.LineEndings = endings
	return f
}

func TestDeliveredRefusesANestedRepository(t *testing.T) {
	f := newFixture(t)
	h, err := f.mgr.Create(context.Background(), f.pre, runID, nodeA)
	if err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(h.Path(), "nested")
	writeFile(t, filepath.Join(nested, "n.txt"), "n\n")
	gitIn(t, nested, "init", "-q")
	gitIn(t, nested, "add", "n.txt")
	gitIn(t, nested, "commit", "-qm", "nested")
	_, err = f.mgr.Delivered(context.Background(), h)
	wantCode(t, err, CodeNestedRepo)
}
