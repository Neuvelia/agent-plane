//go:build !linux

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/runtime"
)

// Only Linux can hold a check: elsewhere confinement: required is refused in
// preflight.
//
// roadmap: F3.9f-AC4
func TestConfinedCheckIsRefusedOnThisPlatform(t *testing.T) {
	answer, err := nodeExecutor{}.PreflightCheckConfinement(context.Background(), runtime.CheckAsk{Cwd: t.TempDir(), Required: true, NoNetwork: true})
	if err == nil {
		t.Fatalf("answered %+v", answer)
	}
}

// Nor can this platform hold paths.write or network: off, so a Shell loop with a
// test_command check under them is refused and nothing starts.
//
// roadmap: F3.9f-AC7
func TestShellLoopUnderAPolicyIsRefusedOnThisPlatform(t *testing.T) {
	dir := t.TempDir()
	text := strings.Replace(launchGateGraphText(dir, filepath.Join(dir, "checked"), false), "{commands: [/bin/echo]}", `{paths: {write: ["out/**"]}, network: off}`, 1)
	code, _, stderr := invoke(t, context.Background(), "run", writeGraph(t, text), "--policy-mode", "enforce", "--input", "task=x")
	if code != exitGraph || !strings.Contains(stderr, "policy_unenforceable") {
		t.Fatalf("exit = %d: %s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "checked")); err == nil {
		t.Error("the check ran")
	}
}
