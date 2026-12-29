package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

const posixOnly = "imported graphs run /bin/sh and /bin/bash"

// runImported imports source, runs the graph and returns the complete stdout of
// node, read from the stored artifact.
func runImported(t *testing.T, source, node string) string {
	t.Helper()
	code, _, output := importJSONRun(t, importSource(t, source))
	if code != exitOK {
		t.Fatalf("import exit %d", code)
	}
	store := t.TempDir()
	code, out, errout := cli(t, "run", output, "--store-dir", store, "--keep-shell-logs", "--max-concurrency", "2")
	if code != exitOK {
		t.Fatalf("run exit %d: %s %s", code, out, errout)
	}
	runID, all := onlyRun(t, store)
	for _, event := range artifactsOf(all) {
		payload := event.Payload.(events.ArtifactRecordedPayload)
		if string(event.NodeID) == node && string(payload.Stream) == "stdout" {
			return string(readArtifact(t, store, runID, payload))
		}
	}
	t.Fatalf("node %s recorded no stdout", node)
	return ""
}

// Each branch blocks on a FIFO until the other one runs, so the run finishes
// only when both overlap; timeout_s turns a serial run into a failure.
//
// roadmap: F0.1a-AC2
func TestImportedParallelBranchesFeedAThirdNode(t *testing.T) {
	testenv.SkipOnWindows(t, posixOnly)
	dir := t.TempDir()
	for _, fifo := range []string{"to-left", "to-right"} {
		if out, err := exec.Command("mkfifo", filepath.Join(dir, fifo)).CombinedOutput(); err != nil {
			t.Fatalf("mkfifo: %v %s", err, out)
		}
	}
	source := strings.ReplaceAll(`version: 1
name: parallel
nodes:
  left:
    type: shell
    cwd: @CWD@
    timeout_s: 30
    run: "echo go > to-right; read x < to-left; printf 'left\n'"
  right:
    type: shell
    cwd: @CWD@
    timeout_s: 30
    run: "read x < to-right; echo go > to-left; printf 'right\n'"
  join:
    type: shell
    depends_on: [left, right]
    run: |
      printf '%s|%s' {{ nodes.left.output.stdout }} "{{ nodes.right.output.stdout }}"
`, "@CWD@", strconv.Quote(dir))
	want, err := os.ReadFile(filepath.Join("testdata", "agentctl", "parallel.stdout"))
	if err != nil {
		t.Fatal(err)
	}
	if got := runImported(t, source, "join"); got != string(want) {
		t.Fatalf("stdout %q, want %q", got, want)
	}
}

// roadmap: F0.1a-AC6
func TestImportedUpstreamOutputStaysData(t *testing.T) {
	testenv.SkipOnWindows(t, posixOnly)
	const hostile = "$(touch pwned)"
	for name, script := range map[string]string{
		"unquoted":      "printf '%s' {{ nodes.a.output.stdout }}",
		"double quotes": "printf '%s' \"{{ nodes.a.output.stdout }}\"",
		"subshell":      "(printf '%s' {{ nodes.a.output.stdout }})",
		"brace group":   "{ printf '%s' \"{{ nodes.a.output.stdout }}\"; }",
		"assignment":    "v={{ nodes.a.output.stdout }}; printf '%s' \"$v\"",
	} {
		for _, strict := range []string{"false", "true"} {
			t.Run(name+" strict "+strict, func(t *testing.T) {
				dir := t.TempDir()
				source := "version: 1\nname: g\nnodes:\n  a: {type: shell, run: \"printf '%s' '" + hostile + "'\"}\n" +
					"  b:\n    type: shell\n    depends_on: [a]\n    cwd: " + strconv.Quote(dir) + "\n    strict: " + strict + "\n    run: " + strconv.Quote(script) + "\n"
				if got := runImported(t, source, "b"); got != hostile {
					t.Fatalf("stdout %q", got)
				}
				if _, err := os.Stat(filepath.Join(dir, "pwned")); !os.IsNotExist(err) {
					t.Fatalf("pwned exists (%v)", err)
				}
			})
		}
	}
}
