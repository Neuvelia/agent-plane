package model

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var errInjected = errors.New("injected failure")

// faulty counts the write steps and lets fail decide which of them fail.
func faulty(fail func(step string) bool) disk {
	real := osDisk()
	check := func(step string) error {
		if fail(step) {
			return errInjected
		}
		return nil
	}
	return disk{
		mkdir: func(dir string) error {
			if err := check("mkdir"); err != nil {
				return err
			}
			return real.mkdir(dir)
		},
		stage: func(dir string, data []byte, mode fs.FileMode) (string, error) {
			if err := check("stage"); err != nil {
				return "", err
			}
			return real.stage(dir, data, mode)
		},
		rename: func(from, to string) error {
			if err := check("rename"); err != nil {
				return err
			}
			return real.rename(from, to)
		},
		link: func(from, to string) error {
			if err := check("link"); err != nil {
				return err
			}
			return real.link(from, to)
		},
		remove: func(name string) error {
			if err := check("remove"); err != nil {
				return err
			}
			return real.remove(name)
		},
	}
}

// failNth fails the n-th step and counts all of them.
func failNth(n int, steps *[]string) disk {
	return faulty(func(step string) bool {
		*steps = append(*steps, step)
		return len(*steps) == n
	})
}

var (
	txFiles   = map[string]string{"a": "old a\n", "c/d": "old d\n"}
	txAllowed = []string{"a", "b/new/file", "c/d"}
	txReply   = edit("a", "old a\n", "new a\n") + create("b/new/file", "n\n") + edit("c/d", "old d\n", "new d\n")
)

// A failed step either restores the tree, or is one the writer can do without:
// a link has a fallback, and a failed cleanup is reported as a leftover.
func TestFailureAtAnyWriteStepRestoresOrCompletesTheWrite(t *testing.T) {
	var steps []string
	done := tree(t, txFiles)
	if _, err := applyOn(failNth(0, &steps), done, txAllowed, txReply); err != nil {
		t.Fatal(err)
	}
	// 2 mkdir, 3 new contents, 2 backup links, 2 renames, 1 new link, 3 removals.
	if len(steps) != 13 {
		t.Fatalf("steps = %v, want 13", steps)
	}
	for at, step := range steps {
		root := tree(t, txFiles)
		before := snapshot(t, root)
		var seen []string
		result, err := applyOn(failNth(at+1, &seen), root, txAllowed, txReply)
		tolerated := step == "link" || step == "remove"
		if tolerated != (err == nil) {
			t.Errorf("step %d (%s): error %v", at+1, step, err)
			continue
		}
		after, want := snapshot(t, root), before
		if err == nil {
			want = snapshot(t, done)
			if (step == "remove") != (len(result.Leftovers) == 1) {
				t.Errorf("step %d (%s): leftovers %v", at+1, step, result.Leftovers)
			}
			for _, path := range result.Leftovers {
				if _, ok := after[path]; !ok {
					t.Errorf("step %d: reported leftover %q is not there", at+1, path)
				}
				delete(after, path)
			}
		} else if !errors.Is(err, errInjected) || result.Changed != nil {
			t.Errorf("step %d (%s): result %v, error %v", at+1, step, result, err)
		}
		if !reflect.DeepEqual(after, want) {
			t.Errorf("step %d (%s): tree = %v, want %v", at+1, step, after, want)
		}
	}
}

func TestCleanupFailureDuringRollbackIsReported(t *testing.T) {
	root := tree(t, txFiles)
	d := faulty(func(step string) bool { return step == "rename" || step == "remove" })
	_, err := applyOn(d, root, txAllowed, txReply)
	if err == nil || !strings.Contains(err.Error(), `could not remove "`) {
		t.Fatalf("error = %v", err)
	}
}

func TestFailedRestoreKeepsTheBackupAndSaysSo(t *testing.T) {
	root := tree(t, txFiles)
	renames := 0
	// The first file is installed, then every later rename fails.
	d := faulty(func(step string) bool {
		if step == "rename" {
			renames++
		}
		return step == "rename" && renames > 1
	})
	_, err := applyOn(d, root, txAllowed, txReply)
	if err == nil || !strings.Contains(err.Error(), `workspace left changed at "a"`) {
		t.Fatalf("error = %v", err)
	}
	if got := backups(t, root); !reflect.DeepEqual(got, []string{"old a\n"}) {
		t.Fatalf("backups = %q", got)
	}
}

// backups returns the contents of the temporary files left below root.
func backups(t *testing.T, root string) []string {
	t.Helper()
	var contents []string
	for path, value := range snapshot(t, root) {
		if strings.Contains(path, ".agentplane-edit-") {
			contents = append(contents, value[strings.Index(value, " ")+1:])
		}
	}
	return contents
}

func TestNewFileInstallsWithoutHardLinks(t *testing.T) {
	root := tree(t, txFiles)
	noLinks := func(step string) bool { return step == "link" }
	if _, err := applyOn(faulty(noLinks), root, txAllowed, txReply); err != nil {
		t.Fatal(err)
	}
	if read(t, root, "b/new/file") != "n\n" || read(t, root, "a") != "new a\n" || len(backups(t, root)) != 0 {
		t.Fatalf("tree = %v", snapshot(t, root))
	}
}

func TestRollbackBringsTheOriginalFileBack(t *testing.T) {
	root := tree(t, txFiles)
	before, err := identify(filepath.Join(root, "a"))
	if err != nil {
		t.Fatal(err)
	}
	renames := 0
	d := faulty(func(step string) bool {
		if step == "rename" {
			renames++
		}
		return step == "rename" && renames == 2
	})
	if _, err := applyOn(d, root, txAllowed, txReply); !errors.Is(err, errInjected) {
		t.Fatal(err)
	}
	after, err := identify(filepath.Join(root, "a"))
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("a is another file (%v)", err)
	}
}

func TestMakeParentsRefusesAFileAsParent(t *testing.T) {
	root := t.TempDir()
	d := osDisk()
	mkdir := d.mkdir
	d.mkdir = func(dir string) error {
		return errors.Join(mkdir(dir), os.WriteFile(filepath.Join(dir, "c"), []byte("theirs"), 0o644))
	}
	_, err := applyOn(d, root, []string{"b/c/new"}, create("b/c/new", "ours\n"))
	if err == nil || !strings.Contains(err.Error(), "no longer a directory") {
		t.Fatalf("error = %v", err)
	}
	if read(t, root, "b/c") != "theirs" {
		t.Fatal("the other file is gone")
	}
}

func TestReadStopsJustPastTheFileLimit(t *testing.T) {
	root := tree(t, map[string]string{"a": strings.Repeat("x", MaxFileBytes+100)})
	data, err := readBounded(filepath.Join(root, "a"))
	if err != nil || len(data) != MaxFileBytes+1 {
		t.Fatalf("read %d bytes, %v", len(data), err)
	}
}
