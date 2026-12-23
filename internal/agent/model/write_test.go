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
func faulty(steps *int, fail func(int) bool) disk {
	real := osDisk()
	step := func() error {
		*steps++
		if fail(*steps) {
			return errInjected
		}
		return nil
	}
	return disk{
		mkdir: func(dir string) error {
			if err := step(); err != nil {
				return err
			}
			return real.mkdir(dir)
		},
		stage: func(dir string, data []byte, mode fs.FileMode) (string, error) {
			if err := step(); err != nil {
				return "", err
			}
			return real.stage(dir, data, mode)
		},
		rename: func(from, to string) error {
			if err := step(); err != nil {
				return err
			}
			return real.rename(from, to)
		},
	}
}

var (
	txFiles   = map[string]string{"a": "old a\n", "c/d": "old d\n"}
	txAllowed = []string{"a", "b/new/file", "c/d"}
	txReply   = edit("a", "old a\n", "new a\n") + create("b/new/file", "n\n") + edit("c/d", "old d\n", "new d\n")
)

func TestFailureAtAnyWriteStepRestoresTheTree(t *testing.T) {
	steps := 0
	if _, err := applyOn(faulty(&steps, func(int) bool { return false }), tree(t, txFiles), txAllowed, txReply); err != nil {
		t.Fatal(err)
	}
	// 2 mkdir, 3 new contents, 2 backups, 3 renames.
	if steps != 10 {
		t.Fatalf("steps = %d, want 10", steps)
	}
	for at := 1; at <= steps; at++ {
		root := tree(t, txFiles)
		before := snapshot(t, root)
		count := 0
		result, err := applyOn(faulty(&count, func(n int) bool { return n == at }), root, txAllowed, txReply)
		var rejection *Rejection
		if !errors.Is(err, errInjected) || errors.As(err, &rejection) || result.Changed != nil {
			t.Errorf("step %d: result %v, error %v", at, result, err)
		}
		if after := snapshot(t, root); !reflect.DeepEqual(after, before) {
			t.Errorf("step %d: tree = %v, want %v", at, after, before)
		}
	}
}

func TestFailedRestoreKeepsTheBackupAndSaysSo(t *testing.T) {
	root := tree(t, txFiles)
	steps := 0
	// The last rename and then every restoring rename fail.
	_, err := applyOn(faulty(&steps, func(n int) bool { return n >= 10 }), root, txAllowed, txReply)
	if err == nil || !strings.Contains(err.Error(), `workspace left changed, restore "a"`) {
		t.Fatalf("error = %v", err)
	}
	var backups []string
	for path, value := range snapshot(t, root) {
		if strings.Contains(path, ".agentplane-edit-") {
			backups = append(backups, value[strings.Index(value, " ")+1:])
		}
	}
	if !reflect.DeepEqual(backups, []string{"old a\n"}) {
		t.Fatalf("backups = %q", backups)
	}
}

// A file that appears between validation and the rename is not overwritten.
func TestConcurrentlyCreatedFileIsKept(t *testing.T) {
	root := t.TempDir()
	name := filepath.Join(root, "new")
	d := osDisk()
	stage := d.stage
	d.stage = func(dir string, data []byte, mode fs.FileMode) (string, error) {
		if err := os.WriteFile(name, []byte("theirs\n"), 0o644); err != nil {
			return "", err
		}
		return stage(dir, data, mode)
	}
	_, err := applyOn(d, root, []string{"new"}, create("new", "ours\n"))
	if err == nil || !strings.Contains(err.Error(), "changed while") {
		t.Fatalf("error = %v", err)
	}
	if got := snapshot(t, root); len(got) != 1 || read(t, root, "new") != "theirs\n" {
		t.Fatalf("tree = %v", got)
	}
}
