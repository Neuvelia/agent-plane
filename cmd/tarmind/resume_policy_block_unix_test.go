//go:build linux || darwin

package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// leakedRun is a stored resumable run of the node writer, which leaves its
// secret in leak.txt of the returned repository.
func leakedRun(t *testing.T, mode string, exit int) (s store.Store, repo, id string) {
	t.Helper()
	testenv.RequireExecutable(t, "/bin/sh")
	t.Setenv(deliveryEnvName, deliveryValue)
	repo, s = scanRepo(t), store.Store{Dir: t.TempDir()}
	code, _, errout := invoke(t, context.Background(), "run", writeGraph(t, secretWriterGraph(repo, mode)), "--store-dir", s.Dir, "--resumable")
	if code != exit {
		t.Fatalf("run exit = %d, want %d: %s", code, exit, errout)
	}
	id, _ = onlyRun(t, s.Dir)
	return s, repo, id
}

// dropLogFrom keeps the log up to the first event of kind for node, exclusive.
func dropLogFrom(t *testing.T, s store.Store, id string, kind events.Type, node string) {
	t.Helper()
	cutLog(t, s, id, kind, node)
	lines := strings.SplitAfter(logBytes(t, s, id), "\n")
	kept := strings.Join(lines[:len(lines)-2], "") // the last element is empty
	if err := os.WriteFile(filepath.Join(s.Dir, id, "events.jsonl"), []byte(kept), 0o600); err != nil {
		t.Fatal(err)
	}
}

func requireLeak(t *testing.T, repo string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repo, "leak.txt"))
	if err != nil || string(data) != deliveryValue {
		t.Fatalf("leak.txt = %q, %v; want the leaked value", data, err)
	}
}

// The process dies after the enforced policy had blocked the node and before
// node_finished. A retry would not see the file that is already there and end
// the run succeeded (ADR-0070, 2026-12-27).
func TestRunsResumeRefusesARetryOfANodeThatLeakedItsSecret(t *testing.T) {
	retry := []string{"--retry", "writer"}
	for name, cut := range map[string]func(*testing.T, store.Store, string){
		"after the red secret check": func(t *testing.T, s store.Store, id string) { cutLog(t, s, id, events.GateCheck, "writer") },
		"before node_finished": func(t *testing.T, s store.Store, id string) {
			dropLogFrom(t, s, id, events.NodeFinished, "writer")
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, repo, id := leakedRun(t, "enforce", exitRun)
			cut(t, s, id)
			for _, args := range [][]string{retry, nil} {
				requireCommandRefused(t, s, id, refusalCase{args: args, exit: exitRun, code: resume.CodePolicyBlocked, message: `node writer: secret_in_workspace "leak.txt"`})
			}
			_, document, _ := resumeJSON(t, s, id, retry...)
			if !slices.Equal(document.Error.Nodes, []string{"writer"}) || !slices.Equal(document.Error.Paths, []cliPath{{NodeID: "writer", Path: "leak.txt"}}) {
				t.Fatalf("error = %+v", document.Error)
			}
			_, out, errout := resumeCLI(t, s, id, retry...)
			testenv.AssertNoSecretText(t, "output", out+errout, deliveryValue)
			testenv.AssertNoSecretBytes(t, s.Dir, deliveryValue)
			requireLeak(t, repo)
			// The log keeps the result, so a clean workspace changes nothing.
			if err := os.Remove(filepath.Join(repo, "leak.txt")); err != nil {
				t.Fatal(err)
			}
			requireCommandRefused(t, s, id, refusalCase{args: retry, exit: exitRun, code: resume.CodePolicyBlocked, message: "start a new run"})
		})
	}
}

func TestRunsResumeRetriesANodeWhoseLeakAuditModeRecorded(t *testing.T) {
	s, _, id := leakedRun(t, "audit", exitOK)
	dropLogFrom(t, s, id, events.NodeFinished, "writer")
	if code, document, errout := resumeJSON(t, s, id, "--retry", "writer"); code != exitOK || document.Status != "succeeded" {
		t.Fatalf("code=%d %+v %s", code, document, errout)
	}
}
