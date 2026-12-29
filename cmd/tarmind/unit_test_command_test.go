package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// Demo B: a test rejects one agent unit, its second attempt is corrected from
// the recorded feedback, and the accepted sibling and the downstream node are
// not run again. The agent is a fake Codex script; the Gate runs a real test.
const unitTestCommandScript = `#!/bin/sh
case "$*" in
 *--version*) echo 'codex-cli 0.169.0';exit;;
 *--help*) echo '--no-daemon --ask-for-approval --sandbox --ignore-user-config --ephemeral --json --color --cd --output-schema --output-last-message';exit;;
esac
while [ $# -gt 0 ];do case "$1" in --cd) shift;work=$1;; --output-last-message) shift;result=$1;; esac;shift;done
cd "$work" || exit 1
prompt=$(cat)
unit=a
case "$prompt" in *UNIT_B*) unit=b;; esac
printf 'call\n' >>"$unit.calls"
candidate=green
summary=a-accepted
if [ "$unit" = b ];then
 candidate=red
 summary=b-rejected
 case "$prompt" in *'UNTRUSTED CHECK FEEDBACK'*) candidate=green;summary=b-corrected;; esac
fi
printf "$candidate" >"$unit.candidate"
printf '{"summary":"%s","artifacts":[]}' "$summary" >"$result"
`

func unitTestCommandGraph(root string) string {
	unit := func(id string) string {
		return fmt.Sprintf(`  %[1]s:
    type: agent
    config: {adapter: codex, workspace: %[2]q, task: UNIT_%[3]s, allowed_paths: ["%[1]s.candidate"]}
    outputs:
      summary: {type: string, required: true}
    loop:
      max_attempts: 3
      gate:
        inputs:
          candidate: {type: string, required: true}
        config: {check_id: tests-%[1]s, kind: test_command, input: candidate, command: /bin/sh, args: [tests.sh, %[1]s.candidate], cwd: %[2]q, side_effects: none}
      bindings:
        - {from: candidate.outputs.summary, to: gate.inputs.candidate}
`, id, root, strings.ToUpper(id))
	}
	return `schema_version: 0
id: unit-test-command
inputs: {}
units: [a, b]
nodes:
` + unit("a") + unit("b") + `  join:
    type: shell
    config:
      command: /bin/sh
      args: [-c, 'printf "%s,%s" "$A" "$B"']
      input_env: {a: A, b: B}
    inputs:
      a: {type: string, required: true}
      b: {type: string, required: true}
    outputs:
      stdout: {type: string}
edges:
  - {from: a.outputs.summary, to: join.inputs.a}
  - {from: b.outputs.summary, to: join.inputs.b}
outputs:
  joined: {from: join.outputs.stdout}
`
}

func unitTestCommandWorkspace(t *testing.T) string {
	t.Helper()
	testenv.RequireDarwinOrLinux(t, "the Codex adapter")
	testenv.RequireExecutable(t, "/usr/bin/git")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "base"}} {
		c := exec.Command("/usr/bin/git", args...)
		c.Dir = root
		if b, err := c.CombinedOutput(); err != nil {
			t.Fatal(err, string(b))
		}
	}
	tests := "#!/bin/sh\n[ \"$(cat \"$1\")\" = green ] || { echo \"$1 is not green\" >&2; exit 1; }\necho passed\n"
	if err := os.WriteFile(filepath.Join(root, "tests.sh"), []byte(tests), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

// roadmap: F1.7-AC1
func TestCLIAgentUnitRejectedByTestIsCorrectedWithoutRerunningSiblings(t *testing.T) {
	root := unitTestCommandWorkspace(t)
	bin := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(bin, []byte(unitTestCommandScript), 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "graph.yaml")
	if err := os.WriteFile(path, []byte(unitTestCommandGraph(root)), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errout bytes.Buffer
	code := runCommand(context.Background(), []string{"run", path, "--adapter", "codex", "--codex-bin", bin, "--max-concurrency", "4", "--json"}, &out, &errout)
	if code != 0 {
		t.Fatalf("code %d: %s %s", code, &out, &errout)
	}
	var doc struct {
		Events  []events.Event `json:"events"`
		Outputs []cliOutput    `json:"outputs"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal(err, out.String())
	}
	for unit, want := range map[string]int{"a": 1, "b": 2} {
		calls, err := os.ReadFile(filepath.Join(root, unit+".calls"))
		if err != nil {
			t.Fatal(err)
		}
		if got := bytes.Count(calls, []byte("call\n")); got != want {
			t.Fatalf("unit %s agent process started %d times, want %d", unit, got, want)
		}
	}
	assertUnitBRejectedThenAccepted(t, doc.Events)
	if len(doc.Outputs) != 1 || doc.Outputs[0].Value != "a-accepted,b-corrected" {
		t.Fatalf("downstream node did not read the accepted outputs: %+v", doc.Outputs)
	}
}

func assertUnitBRejectedThenAccepted(t *testing.T, evs []events.Event) {
	t.Helper()
	var envelopes []events.ReturnEnvelopePayload
	joins := 0
	for _, e := range evs {
		switch e.Type {
		case events.ReturnEnvelope:
			if e.NodeID == "b" {
				envelopes = append(envelopes, e.Payload.(events.ReturnEnvelopePayload))
			}
		case events.NodeStarted:
			if e.NodeID == "join" {
				joins++
			}
		}
	}
	if len(envelopes) != 2 || envelopes[0].Verdict != events.CheckRed || envelopes[1].Verdict != events.CheckGreen {
		t.Fatalf("unit b envelopes = %+v", envelopes)
	}
	red := envelopes[0]
	if red.Reason == "" || len(red.Evidence) == 0 || len(red.IntendedScope) == 0 || red.CheckID != "tests-b" {
		t.Fatalf("red envelope lacks reason, evidence or scope: %+v", red)
	}
	if red.Evidence[0].ExitCode == nil || *red.Evidence[0].ExitCode == 0 || !strings.Contains(string(red.Evidence[0].Stderr), "is not green") {
		t.Fatalf("red evidence = %+v", red.Evidence[0])
	}
	if joins != 1 {
		t.Fatalf("downstream node started %d times", joins)
	}
}
