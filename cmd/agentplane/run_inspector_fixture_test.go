package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"agentplane/internal/testenv"
)

// The revised run inspector's stories (F2.5g) replay a real "fix-issue" run: a
// Shell node reads the issue, an Agent loop with a test_command Gate fails its
// tests three times with --record-diffs on, and the human review and the Shell
// node after it never start. The Agent is a fake Codex script (a real model run
// is not reproducible), the Gate runs a real shell test script, and every event
// is the engine's own output. This test fails when the recording no longer
// matches what the engine emits; AGENTPLANE_UPDATE_FIXTURES=1 rewrites it.
const runInspectorFixture = fixtureDir + "/fix-issue-failed.json"

// runInspectorGraph is the graph of that run, for the stories' YAML view; the
// workspace path is replaced like in the events.
const runInspectorGraph = fixtureDir + "/fix-issue-failed.yaml"

// The parser the fake agent edits, one version per attempt. Each attempt fixes
// one more case of the test script below, so the failing count goes 4, 2, 1.
var rangeVersions = []string{
	"package graph\n\nimport \"strings\"\n\n// ParseRange parses \"lo-hi\"; an empty hi means no upper bound.\nfunc ParseRange(s string) (lo, hi string) {\n\tparts := strings.Split(s, \"-\")\n\treturn parts[0], parts[1]\n}\n",
	"package graph\n\nimport \"strings\"\n\n// ParseRange parses \"lo-hi\"; an empty hi means no upper bound.\nfunc ParseRange(s string) (lo, hi string) {\n\tparts := strings.Split(s, \"-\")\n\tlo, hi = parts[0], parts[1]\n\tif hi == \"\" { hi = lo } // TODO\n\treturn lo, hi\n}\n",
	"package graph\n\nimport \"strings\"\n\n// ParseRange parses \"lo-hi\"; an empty hi means no upper bound.\nfunc ParseRange(s string) (lo, hi string) {\n\tif s == \"\" { return \"\", \"\" }\n\tparts := strings.Split(s, \"-\")\n\tlo, hi = parts[0], parts[1]\n\tif hi == \"\" { hi = lo }\n\tif lo > hi { lo, hi = hi, lo }\n\treturn lo, hi\n}\n",
	"package graph\n\nimport \"strings\"\n\n// ParseRange parses \"lo-hi\"; an empty hi means no upper bound.\nfunc ParseRange(s string) (lo, hi string) {\n\tif s == \"\" { return \"\", \"\" }\n\tlo, hi, ok := strings.Cut(s, \"-\")\n\tif ok && hi == \"\" { hi = lo } // still wrong\n\tif lo > hi { lo, hi = hi, lo }\n\treturn lo, hi\n}\n",
}

// The Gate's test script: one marker per case, printed like `go test -v`.
const rangeTests = `#!/bin/sh
f=internal/graph/range.go
fail=0
check() {
  if grep -q "$2" "$f"; then echo "--- PASS: TestParseRange/$1 (0.00s)"; else echo "--- FAIL: TestParseRange/$1 (0.00s)"; echo "    range_test.go:$3: $4"; fail=$((fail+1)); fi
}
check empty 'if s == ""' 12 'want [] got panic: index out of range'
check reversed 'lo > hi' 27 'want [1 5] got [5 1]'
check negative 'strings.Cut' 34 'want [-3 0] got [ 3]'
check open_ended 'hi = Unbounded' 41 'want [3 ∞) got [3 3]'
if [ "$fail" -eq 1 ]; then echo "FAIL"; echo "1 test failing"; exit 1; fi
if [ "$fail" -gt 1 ]; then echo "FAIL"; echo "$fail tests failing"; exit 1; fi
echo ok
`

func fixIssueRepo(t *testing.T) (graphPath, codexBin, workspace string) {
	t.Helper()
	testenv.RequireDarwinOrLinux(t, "the Codex adapter")
	testenv.RequireExecutable(t, "/usr/bin/git")
	workspace = t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspace, "internal", "graph"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"internal/graph/range.go": rangeVersions[0], "tests.sh": rangeTests}
	for p, body := range files {
		if err := os.WriteFile(filepath.Join(workspace, p), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		c := exec.Command("/usr/bin/git", args...)
		c.Dir = workspace
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q")
	git("add", ".")
	git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "base")

	bin := t.TempDir()
	for i, body := range rangeVersions[1:] {
		if err := os.WriteFile(filepath.Join(bin, fmt.Sprintf("v%d.go", i+1)), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	codexBin = filepath.Join(bin, "codex")
	// The attempt number lives next to the script, outside the workspace, so
	// it never shows up as a changed file.
	script := fmt.Sprintf(`#!/bin/sh
case "$*" in
 *--version*) echo 'codex-cli 0.169.0';exit;;
 *--help*) echo '--no-daemon --ask-for-approval --sandbox --ignore-user-config --ephemeral --json --color --cd --output-schema --output-last-message';exit;;
esac
while [ $# -gt 0 ];do case "$1" in --cd) shift;work=$1;; --output-last-message) shift;result=$1;; esac;shift;done
cat >/dev/null
n=$(cat %[1]q/count 2>/dev/null || echo 0); n=$((n+1)); echo $n >%[1]q/count
cp %[1]q/v$n.go "$work/internal/graph/range.go"
printf '{"summary":"attempt %%s: edited internal/graph/range.go","artifacts":[]}' "$n" >"$result"
`, bin)
	if err := os.WriteFile(codexBin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	graphPath = filepath.Join(t.TempDir(), "fix-issue.yaml")
	doc := fmt.Sprintf(`schema_version: 0
id: fix-issue
inputs: {}
nodes:
  read-issue:
    type: shell
    config:
      command: /usr/bin/printf
      args: ["#142 Range parser drops an open upper bound"]
    outputs:
      stdout: {type: string, required: true}
  implement:
    type: agent
    inputs:
      task: {type: string, required: true}
    config: {adapter: codex, workspace: %[1]q, allowed_paths: ["internal/graph/"]}
    outputs:
      summary: {type: string, required: true}
    loop:
      max_attempts: 3
      gate:
        inputs:
          candidate: {type: string, required: true}
        config: {check_id: tests, kind: test_command, input: candidate, command: /bin/sh, args: [tests.sh], cwd: %[1]q, side_effects: none}
      bindings:
        - {from: candidate.outputs.summary, to: gate.inputs.candidate}
  review:
    type: human
    config:
      prompt: Review the change before a pull request is opened.
      context_inputs: [summary]
    inputs:
      summary: {type: string, required: true}
    outputs:
      decision: {type: string, required: true}
  open-pr:
    type: shell
    config:
      command: /usr/bin/printf
      args: ["pull request opened\n"]
    inputs:
      decision: {type: string, required: true}
edges:
  - {from: read-issue.outputs.stdout, to: implement.inputs.task}
  - {from: implement.outputs.summary, to: review.inputs.summary}
  - {from: review.outputs.decision, to: open-pr.inputs.decision}
outputs: {}
`, workspace)
	if err := os.WriteFile(graphPath, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	return graphPath, codexBin, workspace
}

func TestDesktopRunInspectorFixIssueFixture(t *testing.T) {
	graphPath, codexBin, workspace := fixIssueRepo(t)
	t.Setenv("TMPDIR", t.TempDir())
	var out, errout bytes.Buffer
	args := []string{"run", graphPath, "--adapter", "codex", "--codex-bin", codexBin, "--json", "--record-diffs", "--approve", "review", "--store-dir", t.TempDir()}
	if code := runCommand(context.Background(), args, &out, &errout); code == 0 {
		t.Fatalf("the run should fail at its tests gate; stdout=%s stderr=%s", &out, &errout)
	}
	var response struct {
		Events json.RawMessage `json:"events"`
	}
	if err := json.Unmarshal(out.Bytes(), &response); err != nil || len(response.Events) == 0 {
		t.Fatalf("%v: %s", err, &out)
	}
	var v any
	if err := json.Unmarshal(response.Events, &v); err != nil {
		t.Fatal(err)
	}
	got, _ := json.MarshalIndent(v, "", " ")
	got = bytes.ReplaceAll(got, []byte(workspace), []byte("__WORKSPACE__"))
	got = bytes.ReplaceAll(got, []byte(filepath.Dir(codexBin)), []byte("__BIN__"))
	got = append(got, '\n')
	assertFixIssueShape(t, got)
	doc, err := os.ReadFile(graphPath)
	if err != nil {
		t.Fatal(err)
	}
	doc = bytes.ReplaceAll(doc, []byte(workspace), []byte("__WORKSPACE__"))
	if os.Getenv("AGENTPLANE_UPDATE_FIXTURES") == "1" {
		for path, body := range map[string][]byte{runInspectorFixture: got, runInspectorGraph: doc} {
			if err := os.WriteFile(path, body, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	if want, err := os.ReadFile(runInspectorGraph); err != nil || !bytes.Equal(want, doc) {
		t.Errorf("%s is out of date (%v): run the cmd/agentplane tests with AGENTPLANE_UPDATE_FIXTURES=1", runInspectorGraph, err)
	}
	want, err := os.ReadFile(runInspectorFixture)
	if err != nil {
		t.Fatalf("%v (record it with AGENTPLANE_UPDATE_FIXTURES=1)", err)
	}
	if g, w := normalizeRunEvents(t, got), normalizeRunEvents(t, want); !reflect.DeepEqual(g, w) {
		t.Errorf("%s is out of date: run the cmd/agentplane tests with AGENTPLANE_UPDATE_FIXTURES=1", runInspectorFixture)
	}
}

// assertFixIssueShape pins what the stories rely on: three red attempts with
// attempt diffs, and the two nodes after implement never started.
func assertFixIssueShape(t *testing.T, raw []byte) {
	t.Helper()
	var evs []struct {
		Type    string         `json:"type"`
		NodeID  string         `json:"node_id"`
		Payload map[string]any `json:"payload"`
	}
	if err := json.Unmarshal(raw, &evs); err != nil {
		t.Fatal(err)
	}
	reds, diffs := 0, 0
	for _, e := range evs {
		switch e.Type {
		case "gate_check":
			if e.Payload["verdict"] == "red" {
				reds++
			}
		case "attempt_diff":
			if p, _ := e.Payload["path"].(string); p == "internal/graph/range.go" {
				diffs++
			}
		}
	}
	if reds != 3 || diffs != 3 {
		t.Fatalf("red checks=%d range.go diffs=%d, want 3 and 3", reds, diffs)
	}
	if !strings.Contains(string(raw), `"run_finished"`) {
		t.Fatal("the recording has no run_finished")
	}
}

// normalizeRunEvents blanks per-run values (IDs keep their pattern of
// references, times and durations, hashes of the run) so the comparison sees
// only what the engine decided and recorded.
func normalizeRunEvents(t *testing.T, raw []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	var walk func(any) any
	walk = func(x any) any {
		switch x := x.(type) {
		case map[string]any:
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				switch k {
				case "run_id", "node_run_id", "attempt_id", "previous_attempt_id", "source_run_id", "source_node_run_id":
					s, _ := x[k].(string)
					if _, ok := ids[s]; !ok {
						ids[s] = fmt.Sprintf("id-%d", len(ids)+1)
					}
					x[k] = ids[s]
				case "timestamp", "duration_ns", "duration_ms", "baseline_head", "graph_version", "source_graph_version", "repo_commit", "repo_id", "repo_name", "repo_branch", "runtime_version", "task_fingerprint", "head", "commit":
					x[k] = "<per-run>"
				default:
					x[k] = walk(x[k])
				}
			}
			return x
		case []any:
			for i := range x {
				x[i] = walk(x[i])
			}
			return x
		}
		return x
	}
	return walk(v)
}
