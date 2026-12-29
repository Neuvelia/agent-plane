//go:build linux || darwin

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/proctree"
)

// A write that fails changes nothing about what was done. (Windows cannot
// replace a file that is open.)
func TestARecordThatCannotBeWrittenGivesOneLineAndTheSameExitCode(t *testing.T) {
	dir := deadRunner(t, 200, 201)
	path := filepath.Join(dir, orphanRun, "processes.jsonl")
	replaced := false
	fake := &fakeStop{answer: func(int) (proctree.Outcome, error) {
		if !replaced {
			replaced = true
			data, readErr := os.ReadFile(path)
			other := path + ".new"
			if err := errors.Join(readErr, os.WriteFile(other, data, 0o600), os.Rename(other, path)); err != nil {
				t.Error(err)
			}
		}
		return proctree.Outcome{Method: proctree.MethodGraceful}, nil
	}}
	code, out, errOut := terminate(t, context.Background(), scriptedTerminator(dir, fake), false)
	if code != exitOK || len(fake.asked) != 2 || !strings.Contains(out, "pid 201: graceful") {
		t.Fatalf("code=%d asked=%v out=%q", code, fake.asked, out)
	}
	if strings.Count(errOut, "\n") != 1 || !strings.Contains(errOut, "could not be recorded") || strings.Contains(errOut, dir) {
		t.Fatalf("stderr %q", errOut)
	}
	if strings.Contains(readRunFile(t, dir, "processes.jsonl"), "resolved") {
		t.Fatal("a line went to the replaced file")
	}
}
