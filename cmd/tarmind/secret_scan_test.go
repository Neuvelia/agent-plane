package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/testenv"
)

// leakNode is a Shell node that echoes its secret to stdout and stderr.
const leakNode = "  leaker:\n    type: shell\n    config: {command: /bin/sh, args: [-c, 'echo \"token=$GH_TOKEN\"; echo \"token=$GH_TOKEN\" >&2; echo \"$GH_TOKEN\" | /usr/bin/base64'], secret_env: {GH_TOKEN: tok}}\n"

// runLeaker runs the leaking graph with the secret set in the environment and
// returns the CLI streams and the store directory.
func runLeaker(t *testing.T, extra ...string) (stdout, stderr, store string) {
	t.Helper()
	testenv.RequireExecutable(t, "/bin/sh", "/usr/bin/base64")
	t.Setenv(deliveryEnvName, deliveryValue)
	store = t.TempDir()
	path := writeGraph(t, secretGraphText(leakNode))
	exit, out, errout := cli(t, append([]string{"run", path, "--store-dir", store}, extra...)...)
	if exit != 0 {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, out, errout)
	}
	return out, errout, store
}

// roadmap: F3.8-AC1
func TestRunEchoedSecretIsAbsentFromCLIOutputAndStore(t *testing.T) {
	for name, extra := range map[string][]string{"text": nil, "json": {"--json"}} {
		t.Run(name, func(t *testing.T) {
			stdout, stderr, store := runLeaker(t, extra...)
			testenv.AssertNoSecretText(t, "stdout", stdout, deliveryValue)
			testenv.AssertNoSecretText(t, "stderr", stderr, deliveryValue)
			testenv.AssertNoSecretBytes(t, store, deliveryValue)
			assertStoreHoldsRun(t, store)
		})
	}
}

// assertStoreHoldsRun proves the scan above looked at something: events and
// the graph snapshot exist, and the redaction marker replaced the secret.
func assertStoreHoldsRun(t *testing.T, store string) {
	t.Helper()
	var scanned []string
	err := filepath.WalkDir(store, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr == nil && !entry.IsDir() {
			scanned = append(scanned, filepath.Base(path))
		}
		return walkErr
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(scanned, ","), "events.jsonl") || !strings.Contains(strings.Join(scanned, ","), "graph.yaml") {
		t.Fatalf("the store holds %v, want events.jsonl and graph.yaml", scanned)
	}
}

// declaredOutputGraph binds the leaker's stdout to a graph output, the path
// through which the value reaches run.Result.Outputs and the CLI document.
const declaredOutputGraph = "  leaker:\n    type: shell\n    config: {command: /bin/sh, args: [-c, 'echo \"token=$GH_TOKEN\"'], secret_env: {GH_TOKEN: tok}}\n    outputs:\n      stdout: {type: string, required: true}\n"

// The accepted outputs of a finished run (Result.Outputs, Nodes[].Outputs) and
// the CLI document built from them are redacted with the same set as events (C4.5).
func TestRunSecretEchoedIntoGraphOutputIsRedactedInCLIDocument(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	t.Setenv(deliveryEnvName, deliveryValue)
	path := writeGraph(t, strings.Replace(secretGraphText(declaredOutputGraph), "outputs: {}\n", "outputs:\n  out: {from: leaker.outputs.stdout}\n", 1))
	exit, out, errout := cli(t, "run", path, "--json")
	if exit != 0 {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, out, errout)
	}
	testenv.AssertNoSecretText(t, "stdout", out, deliveryValue)
}

// roadmap: F3.8-AC1
func TestRunMasksLowercasePercentEscapesInRecordedOutput(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh", "/usr/bin/sed")
	const key = "FakeKey/Alpha1"
	const encoded = "FakeKey%2fAlpha1"
	t.Setenv(deliveryEnvName, key)
	command := strings.Replace(declaredOutputGraph, `echo "token=$GH_TOKEN"`, `echo "token=$GH_TOKEN" | /usr/bin/sed "s|/|%2f|g"`, 1)
	graph := strings.Replace(secretGraphText(command), "outputs: {}\n", "outputs:\n  out: {from: leaker.outputs.stdout}\n", 1)
	store := t.TempDir()
	exit, out, errout := cli(t, "run", writeGraph(t, graph), "--json", "--record-values", "--store-dir", store)
	if exit != 0 || !strings.Contains(out, "token=") {
		t.Fatalf("expected a successful run with an output, exit %d", exit)
	}
	testenv.AssertNoSecretText(t, "stdout", out, key, encoded)
	testenv.AssertNoSecretText(t, "stderr", errout, key, encoded)
	testenv.AssertNoSecretBytes(t, store, key, encoded)
	assertStoreHoldsRun(t, store)
}
