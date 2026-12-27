package model

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// meanwhile applies two edits, to "d/first" and then "z", runs act just before
// "z" is renamed, which then fails, and returns the error of the rollback.
func meanwhile(t *testing.T, root string, createFirst bool, act func() error) error {
	t.Helper()
	d := osDisk()
	rename := d.rename
	d.rename = func(from, to string) error {
		if filepath.Base(to) == "z" {
			return errors.Join(errInjected, act())
		}
		return rename(from, to)
	}
	reply := create("d/first", "ours\n")
	if !createFirst {
		reply = edit("d/first", "old\n", "ours\n")
	}
	_, err := applyOn(d, root, []string{"d/first", "z"}, reply+edit("z", "old\n", "new\n"))
	if !errors.Is(err, errInjected) {
		t.Fatalf("error = %v", err)
	}
	return err
}

func requireLeftChanged(t *testing.T, err error) {
	t.Helper()
	if !strings.Contains(err.Error(), `workspace left changed at "d/first"`) {
		t.Fatalf("error = %v", err)
	}
}

func TestRollbackKeepsWhatAnotherWriterDidToAnEditedFile(t *testing.T) {
	writes := map[string]func(name string) error{
		"in place": func(name string) error { return os.WriteFile(name, []byte("theirs\n"), 0o644) },
		"replaced by the same content": func(name string) error {
			if err := os.WriteFile(name+".new", []byte("ours\n"), 0o644); err != nil {
				return err
			}
			return os.Rename(name+".new", name)
		},
		"removed": os.Remove,
	}
	for how, write := range writes {
		root := tree(t, map[string]string{"d/first": "old\n", "z": "old\n"})
		name := filepath.Join(root, "d", "first")
		var theirs map[string]string
		err := meanwhile(t, root, false, func() error {
			err := write(name)
			theirs = snapshot(t, root)
			return err
		})
		requireLeftChanged(t, err)
		if got := snapshot(t, root); got["d/first"] != theirs["d/first"] {
			t.Errorf("%s: d/first = %q, want %q", how, got["d/first"], theirs["d/first"])
		}
		if got := backups(t, root); !reflect.DeepEqual(got, []string{"old\n"}) {
			t.Errorf("%s: backups = %q", how, got)
		}
	}
}

func TestRollbackKeepsAChangedCreatedFile(t *testing.T) {
	root := tree(t, map[string]string{"z": "old\n"})
	err := meanwhile(t, root, true, func() error {
		return os.WriteFile(filepath.Join(root, "d", "first"), []byte("theirs\n"), 0o644)
	})
	requireLeftChanged(t, err)
	if read(t, root, "d/first") != "theirs\n" {
		t.Fatal("their content is gone")
	}
}

func TestRollbackDoesNotFollowALinkThatReplacedADirectory(t *testing.T) {
	for how, created := range map[string]bool{"edited": false, "created": true} {
		outside := tree(t, map[string]string{"first": "ours\n"})
		files := map[string]string{"z": "old\n"}
		if !created {
			files["d/first"] = "old\n"
		}
		root := tree(t, files)
		before := snapshot(t, outside)
		err := meanwhile(t, root, created, func() error {
			if err := os.Rename(filepath.Join(root, "d"), filepath.Join(root, "moved")); err != nil {
				return err
			}
			link(t, outside, filepath.Join(root, "d"))
			return nil
		})
		requireLeftChanged(t, err)
		if after := snapshot(t, outside); !reflect.DeepEqual(after, before) {
			t.Errorf("%s: outside tree = %v, want %v", how, after, before)
		}
	}
}

// The directory moves out of the workspace and a link takes its place, so every
// staged name still resolves; only the check before the rename notices.
func TestInstallDoesNotWriteThroughALinkThatReplacedADirectory(t *testing.T) {
	for how, reply := range map[string]string{
		"edit": edit("d/f", "old\n", "new\n"),
		"new":  create("d/f", "new\n"),
	} {
		root := tree(t, map[string]string{"d/keep": "k\n"})
		if how == "edit" {
			root = tree(t, map[string]string{"d/f": "old\n"})
		}
		moved := filepath.Join(t.TempDir(), "d")
		var before map[string]string
		d := osDisk()
		stage := d.stage
		stages := 0
		swap := func() {
			if err := os.Rename(filepath.Join(root, "d"), moved); err != nil {
				t.Fatal(err)
			}
			link(t, moved, filepath.Join(root, "d"))
			before = snapshot(t, moved)
		}
		d.stage = func(dir string, data []byte, mode fs.FileMode) (string, error) {
			name, err := stage(dir, data, mode)
			if stages++; stages == 1 && how == "new" {
				swap()
			}
			return name, err
		}
		linkStep := d.link
		d.link = func(from, to string) error {
			err := linkStep(from, to)
			if how == "edit" && strings.HasSuffix(to, backupSuffix) {
				swap()
			}
			return err
		}
		_, err := applyOn(d, root, []string{"d/f"}, reply)
		if !errors.Is(err, errChanged) {
			t.Errorf("%s: error = %v", how, err)
		}
		after := snapshot(t, moved)
		if after["f"] != before["f"] {
			t.Errorf("%s: wrote outside the workspace: %q", how, after["f"])
		}
	}
}

func TestInstallKeepsContentChangedSinceItWasRead(t *testing.T) {
	root := tree(t, map[string]string{"a": "old\n"})
	d := osDisk()
	linkStep := d.link
	d.link = func(from, to string) error {
		return errors.Join(linkStep(from, to), os.WriteFile(from, []byte("theirs\n"), 0o644))
	}
	_, err := applyOn(d, root, []string{"a"}, edit("a", "old\n", "ours\n"))
	if !errors.Is(err, errChanged) {
		t.Fatalf("error = %v", err)
	}
	if got := snapshot(t, root); len(got) != 1 || read(t, root, "a") != "theirs\n" {
		t.Fatalf("tree = %v", got)
	}
}

// A file that appears between validation and the install is not replaced,
// whether it appears before the last look at the path or right after it.
func TestConcurrentlyCreatedFileIsKept(t *testing.T) {
	for _, when := range []string{"while staging", "just before the link"} {
		root := t.TempDir()
		name := filepath.Join(root, "new")
		theirs := func(now string) error {
			if now != when {
				return nil
			}
			return os.WriteFile(name, []byte("theirs\n"), 0o644)
		}
		d := osDisk()
		stage, linkStep := d.stage, d.link
		d.stage = func(dir string, data []byte, mode fs.FileMode) (string, error) {
			if err := theirs("while staging"); err != nil {
				return "", err
			}
			return stage(dir, data, mode)
		}
		d.link = func(from, to string) error {
			if err := theirs("just before the link"); err != nil {
				return err
			}
			return linkStep(from, to)
		}
		_, err := applyOn(d, root, []string{"new"}, create("new", "ours\n"))
		if !errors.Is(err, errChanged) {
			t.Fatalf("%s: error = %v", when, err)
		}
		if got := snapshot(t, root); len(got) != 1 || read(t, root, "new") != "theirs\n" {
			t.Fatalf("%s: tree = %v", when, got)
		}
	}
}

// Without links the path is looked at again before the rename.
func TestFileAppearingWhereLinksFailIsKept(t *testing.T) {
	root := t.TempDir()
	d := osDisk()
	d.link = func(_, to string) error {
		return errors.Join(os.WriteFile(to, []byte("theirs\n"), 0o644), errors.ErrUnsupported)
	}
	_, err := applyOn(d, root, []string{"new"}, create("new", "ours\n"))
	if !errors.Is(err, errChanged) {
		t.Fatalf("error = %v", err)
	}
	if got := snapshot(t, root); len(got) != 1 || read(t, root, "new") != "theirs\n" {
		t.Fatalf("tree = %v", got)
	}
}

func TestModeChangedSinceTheReadIsKept(t *testing.T) {
	if runtime.GOOS == goosWindows {
		t.Skip("Windows has no Unix permission bits")
	}
	root := tree(t, map[string]string{"a": "old\n"})
	d := osDisk()
	linkStep := d.link
	d.link = func(from, to string) error {
		return errors.Join(linkStep(from, to), os.Chmod(from, 0o600))
	}
	_, err := applyOn(d, root, []string{"a"}, edit("a", "old\n", "new\n"))
	if !errors.Is(err, errChanged) || read(t, root, "a") != "old\n" {
		t.Fatalf("error = %v", err)
	}
}

func TestRollbackKeepsADirectoryThatReplacedTheCreatedOne(t *testing.T) {
	root := tree(t, map[string]string{"z": "old\n"})
	d := osDisk()
	rename := d.rename
	d.rename = func(from, to string) error {
		if filepath.Base(to) != "z" {
			return rename(from, to)
		}
		made := filepath.Join(root, "n")
		return errors.Join(errInjected, os.Rename(made, made+".moved"), os.Mkdir(made, 0o755))
	}
	_, err := applyOn(d, root, []string{"n/file", "z"}, create("n/file", "ours\n")+edit("z", "old\n", "new\n"))
	if !errors.Is(err, errInjected) {
		t.Fatal(err)
	}
	if _, ok := snapshot(t, root)["n"]; !ok {
		t.Fatalf("their directory is gone: %v", err)
	}
}
