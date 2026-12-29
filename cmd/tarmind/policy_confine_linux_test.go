package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/adapter/confine"
	"github.com/Neuvelia/tarmind/internal/adapter/hostprobe"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

func requireLandlock(t *testing.T) {
	t.Helper()
	testenv.RequireLandlock(t, confine.Available())
}

func confinedGraphText(dir, script string) string {
	return corpusHead + "inputs: {}\nnodes:\n  w:\n    type: shell\n    config: {command: /bin/sh, args: [-c, " + quote(script) + "], cwd: " + quote(dir) + ", policy: {paths: {write: [\"out/**\"]}}}\nedges: []\noutputs: {}\n"
}

func writeState(t *testing.T, document cliDocument) events.PolicyPermission {
	t.Helper()
	for _, e := range *document.Events {
		if e.Type != events.PolicyEvaluated {
			continue
		}
		for _, permission := range e.Payload.(events.PolicyEvaluatedPayload).Permissions {
			if permission.Name == events.PolicyPermissionPathsWrite {
				return permission
			}
		}
	}
	t.Fatal("no policy_evaluated with paths_write")
	return events.PolicyPermission{}
}

// Row 5 of the acceptance map, on the built CLI: in enforce mode a write inside
// the allowed directory works, one outside fails as an ordinary error of the
// node, and the record says prevented and applied.
//
// roadmap: F3.9-AC1
func TestLandlockConfinesShellWrites(t *testing.T) {
	requireLandlock(t)
	binary := buildGoldenBinary(t)
	for name, tc := range map[string]struct {
		script string
		exit   int
		kind   run.FailureKind
	}{
		"inside":  {"echo x > out/a.txt", exitOK, ""},
		"outside": {"echo x > out/a.txt; echo x > stray.txt", exitRun, run.FailureExecutor},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := writeGraph(t, confinedGraphText(dir, tc.script))
			stdout, stderr, exit := runGolden(t, binary, "run", path, "--policy-mode", "enforce", "--json")
			if exit != tc.exit {
				t.Fatalf("exit = %d, want %d: %s\n%s", exit, tc.exit, stderr, stdout)
			}
			document := runDocument(t, string(stdout))
			if state := writeState(t, document); state.State != events.PolicyStatePrevented || !state.Applied {
				t.Errorf("paths_write = %+v, want prevented and applied", state)
			}
			if got := violations(document); len(got) != 0 {
				t.Errorf("violations = %+v, want none: the kernel's refusal is the node's own error", got)
			}
			if tc.kind != "" && (document.Failure == nil || document.Failure.Kind != tc.kind) {
				t.Errorf("failure = %+v, want %s", document.Failure, tc.kind)
			}
			if _, err := os.Stat(filepath.Join(dir, "out", "a.txt")); err != nil {
				t.Errorf("the allowed write is missing: %v", err)
			}
			if _, err := os.Stat(filepath.Join(dir, "stray.txt")); err == nil {
				t.Error("the write outside the allowed directory happened")
			}
		})
	}
}

// Two nodes, each held to its own directory, cannot together write outside: the
// first replaces the second's directory with a link, and the second is refused
// instead of being granted what the link leads to.
//
// roadmap: F3.9-AC1
func TestNeighbourCannotMoveTheGrantOfAConfinedNode(t *testing.T) {
	requireLandlock(t)
	base := t.TempDir()
	for _, name := range []string{"ws/build", "victim"} {
		if err := os.MkdirAll(filepath.Join(base, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	workspace := filepath.Join(base, "ws")
	const policy = `, policy: {paths: {write: ["./"]}}}` + "\n"
	text := corpusHead + "inputs: {}\nnodes:\n" +
		"  a:\n    type: shell\n    config: {command: /bin/sh, args: [-c, 'rmdir build && ln -s ../victim build && echo done'], cwd: " + quote(workspace) + policy +
		"    outputs: {stdout: {type: string, required: true}}\n" +
		"  b:\n    type: shell\n    config: {command: /bin/sh, args: [-c, 'echo x > owned.txt'], cwd: " + quote(filepath.Join(workspace, "build")) + policy +
		"    inputs: {after: {type: string, required: true}}\n" +
		"edges:\n  - {from: a.outputs.stdout, to: b.inputs.after}\noutputs: {}\n"
	code, stdout, stderr := invoke(t, context.Background(), "run", writeGraph(t, text), "--policy-mode", "enforce", "--json")
	if code != exitRun {
		t.Fatalf("exit = %d, want %d: %s", code, exitRun, stderr)
	}
	document := runDocument(t, stdout)
	if document.Failure == nil || document.Failure.Kind != run.FailurePolicyBlocked {
		t.Errorf("failure = %+v, want policy_blocked", document.Failure)
	}
	if got := violations(document); len(got) != 1 || got[0].Reason != events.PolicyReasonEnforcementUnavailable {
		t.Errorf("violations = %+v, want one enforcement_unavailable", got)
	}
	if _, err := os.Stat(filepath.Join(base, "victim", "owned.txt")); err == nil {
		t.Error("the node wrote outside its directory")
	}
}

// Audit mode confines nothing, also where the kernel could.
//
// roadmap: F3.9-AC6
func TestAuditModeConfinesNoShellWrite(t *testing.T) {
	dir := t.TempDir()
	path := writeGraph(t, confinedGraphText(dir, "echo x > stray.txt"))
	code, stdout, stderr := invoke(t, context.Background(), "run", path, "--json")
	if code != exitOK {
		t.Fatalf("exit = %d: %s", code, stderr)
	}
	if state := writeState(t, runDocument(t, stdout)); state.Applied || state.State == events.PolicyStatePrevented {
		t.Errorf("paths_write = %+v, want not applied and not prevented", state)
	}
	if _, err := os.Stat(filepath.Join(dir, "stray.txt")); err != nil {
		t.Errorf("audit mode stopped the write: %v", err)
	}
}

// What the kernel cannot hold exactly is refused before the run starts.
//
// roadmap: F3.9-AC1
func TestEnforceRefusesWritesItCannotHoldExactly(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "checked")
	const policy = "{paths: {write: [\"out/**\"]}}"
	if err := os.MkdirAll(filepath.Join(dir, "inside"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("inside", filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"a file of that name":  strings.Replace(confinedGraphText(dir, "true"), "out/**", "file/**", 1),
		"a link inside":        strings.Replace(confinedGraphText(dir, "true"), "out/**", "alias/**", 1),
		"a single file":        strings.Replace(confinedGraphText(dir, "true"), "out/**", "out/a.txt", 1),
		"a test_command check": strings.Replace(launchGateGraphText(dir, marker, false), "{commands: [/bin/echo]}", policy, 1),
	} {
		t.Run(name, func(t *testing.T) {
			args := []string{"run", writeGraph(t, text), "--policy-mode", "enforce"}
			if strings.Contains(text, "task:") {
				args = append(args, "--input", "task=x")
			}
			code, _, stderr := invoke(t, context.Background(), args...)
			if code != exitGraph || !strings.Contains(stderr, "policy_unenforceable") {
				t.Fatalf("exit = %d, want %d with policy_unenforceable: %s", code, exitGraph, stderr)
			}
			if _, err := os.Stat(marker); err == nil {
				t.Error("the check ran")
			}
		})
	}
}

// Acceptance map A16: stopping a run ends a confined command and what it started.
func TestConfinedChildIsCancelled(t *testing.T) {
	requireLandlock(t)
	dir := t.TempDir()
	ready := filepath.Join(dir, "out", "ready")
	path := writeGraph(t, confinedGraphText(dir, "sleep 600 & echo $! > out/ready.tmp; mv out/ready.tmp out/ready; wait"))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(ready); err == nil {
				cancel()
				return
			}
			time.Sleep(5 * time.Millisecond) // the command has no other way to tell us
		}
	}()
	code, _, stderr := invoke(t, ctx, "run", path, "--policy-mode", "enforce", "--json")
	if code == exitOK {
		t.Fatalf("exit = %d: %s", code, stderr)
	}
	pid, err := os.ReadFile(ready)
	if err != nil {
		t.Fatalf("the command never started: %v, %s", err, stderr)
	}
	stat, err := os.ReadFile(filepath.Join("/proc", strings.TrimSpace(string(pid)), "stat"))
	if err == nil && !strings.Contains(string(stat), ") Z ") {
		t.Fatalf("the grandchild still runs: %s", stat)
	}
}

// The probe and the helper must agree on what the machine offers, or preflight
// would promise what a launch refuses.
func TestLandlockProbeAgreesWithTheHelper(t *testing.T) {
	facts, err := (hostprobe.Host{}).Probe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if available := confine.Available() == nil; facts.Landlock != available {
		t.Fatalf("probe says %v, helper says %v", facts.Landlock, available)
	}
}
