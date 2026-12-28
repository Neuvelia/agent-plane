//go:build linux || darwin

package main

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// Ctrl+C during the checks is an interrupted command that appends nothing.
func TestRunsResumeInterruptedDuringTheChecks(t *testing.T) {
	s, binary, id := agentRun(t)
	cutLog(t, s, id, events.NodeStarted, "agent")
	before := logBytes(t, s, id)
	// The adapter check blocks in the binary until the context is cancelled.
	fifo := filepath.Join(t.TempDir(), "checking")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binary, []byte("#!/bin/sh\necho >'"+fifo+"'\nexec sleep 60\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, mode := range [][]string{{"--json"}, nil} {
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			_, _ = os.ReadFile(fifo)
			cancel()
		}()
		code, out, errout := invoke(t, ctx, append([]string{"runs", "resume", id, "--store-dir", s.Dir, "--retry", "agent", "--codex-bin", binary}, mode...)...)
		cancel()
		if code != exitInterrupted || logBytes(t, s, id) != before {
			t.Fatalf("%v: code=%d %q %q", mode, code, out, errout)
		}
	}
}

// So is one that was cancelled before the first check.
func TestRunsResumeCancelledFromTheStart(t *testing.T) {
	s, _, id := cutRun(t)
	before := logBytes(t, s, id)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	code, out, errout := invoke(t, ctx, "runs", "resume", id, "--store-dir", s.Dir, "--retry", "b", "--json")
	if code != exitInterrupted || logBytes(t, s, id) != before {
		t.Fatalf("code=%d %q %q", code, out, errout)
	}
}
