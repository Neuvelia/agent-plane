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

// A network file system can carry out a rename or link and still report an
// error. The hooks here do the real step and then fail.

func requireUntouched(t *testing.T, root string, before map[string]string, err error) {
	t.Helper()
	if err == nil || strings.Contains(err.Error(), "left changed") {
		t.Fatalf("error = %v", err)
	}
	if after := snapshot(t, root); !reflect.DeepEqual(after, before) {
		t.Fatalf("tree = %v, want %v (%v)", after, before, err)
	}
}

func TestRenameThatTookEffectAndFailedIsUndone(t *testing.T) {
	root := tree(t, map[string]string{"a": "old\n"})
	before := snapshot(t, root)
	d := osDisk()
	rename, calls := d.rename, 0
	d.rename = func(from, to string) error {
		err := rename(from, to)
		if calls++; calls == 1 {
			return errors.Join(errInjected, err)
		}
		return err
	}
	_, err := applyOn(d, root, []string{"a"}, edit("a", "old\n", "new\n"))
	requireUntouched(t, root, before, err)
}

func TestLinkThatTookEffectAndFailedIsUndone(t *testing.T) {
	for name, failure := range map[string]error{"EEXIST": fs.ErrExist, "EIO": errInjected} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			d := osDisk()
			linkStep := d.link
			d.link = func(from, to string) error { return errors.Join(linkStep(from, to), failure) }
			_, err := applyOn(d, root, []string{"new"}, create("new", "ours\n"))
			requireUntouched(t, root, map[string]string{}, err)
		})
	}
}

func TestBackupLinkThatTookEffectAndFailedIsUsed(t *testing.T) {
	d := osDisk()
	linkStep := d.link
	d.link = func(from, to string) error { return errors.Join(linkStep(from, to), errInjected) }
	reply := edit("a", "old\n", "new\n")

	root := tree(t, map[string]string{"a": "old\n"})
	result, err := applyOn(d, root, []string{"a"}, reply)
	if err != nil || len(result.Leftovers) != 0 || len(snapshot(t, root)) != 1 {
		t.Fatalf("result %v, error %v, tree %v", result, err, snapshot(t, root))
	}

	root = tree(t, map[string]string{"a": "old\n"})
	original, err := identify(filepath.Join(root, "a"))
	if err != nil {
		t.Fatal(err)
	}
	rename, calls := d.rename, 0
	d.rename = func(from, to string) error {
		if calls++; calls == 1 {
			return errInjected
		}
		return rename(from, to)
	}
	before := snapshot(t, root)
	_, err = applyOn(d, root, []string{"a"}, reply)
	requireUntouched(t, root, before, err)
	restored, err := identify(filepath.Join(root, "a"))
	if err != nil || !os.SameFile(original, restored) {
		t.Fatalf("a is another file (%v)", err)
	}
}

// When the target cannot be looked at, the backup stays.
func TestBackupStaysWhenTheInstallCannotBeTold(t *testing.T) {
	if runtime.GOOS == goosWindows {
		t.Skip("Windows reports a path below a file as missing, not as unreadable")
	}
	root := tree(t, map[string]string{"d/a": "old\n"})
	d := osDisk()
	d.rename = func(string, string) error {
		dir := filepath.Join(root, "d")
		return errors.Join(errInjected, os.Rename(dir, dir+".moved"), os.WriteFile(dir, nil, 0o644))
	}
	_, err := applyOn(d, root, []string{"d/a"}, edit("d/a", "old\n", "new\n"))
	if err == nil || !strings.Contains(err.Error(), `may be left changed at "d/a"`) ||
		!strings.Contains(err.Error(), "was kept as") {
		t.Fatalf("error = %v", err)
	}
}

// Removing a hard link to a read-only file clears the attribute on Windows, so
// this test decides there; elsewhere it holds either way.
func TestAbortedEditLeavesAReadOnlyFileReadOnly(t *testing.T) {
	root := tree(t, map[string]string{"a": "old\n"})
	name := filepath.Join(root, "a")
	if err := os.Chmod(name, 0o444); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, root)
	d := osDisk()
	d.rename = func(string, string) error { return errInjected }
	_, err := applyOn(d, root, []string{"a"}, edit("a", "old\n", "new\n"))
	requireUntouched(t, root, before, err)
}

func TestCanLinkBackup(t *testing.T) {
	cases := []struct {
		goos string
		mode fs.FileMode
		want bool
	}{
		{goosWindows, 0o444, false},
		{goosWindows, 0o666, true},
		{"linux", 0o444, true},
		{"darwin", 0o400, true},
	}
	for _, c := range cases {
		if got := canLinkBackup(c.goos, c.mode); got != c.want {
			t.Errorf("canLinkBackup(%s, %v) = %v", c.goos, c.mode, got)
		}
	}
}
