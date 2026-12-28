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

	"agentplane/internal/domain/events"
	"agentplane/internal/testenv"
)

// Demo B (#497): an agent unit is rejected by a real test, the return envelope
// names reason, evidence and scope, attempt 2 of that unit alone passes, and
// the accepted sibling is not run again. The Agent is a fake Codex script.
//
// roadmap: F1.7-AC1
func TestCLIFakeCodexUnitRejectedByTestIsCorrectedWithoutRerunningSibling(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the Codex adapter")
	testenv.RequireExecutable(t, "/usr/bin/git")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "base"}} {
		c := exec.Command("/usr/bin/git", args...)
		c.Dir = root
		if b, e := c.CombinedOutput(); e != nil {
			t.Fatal(e, string(b))
		}
	}
	for _, unit := range []string{"a", "b"} {
		test := "#!/bin/sh\ngrep -q green " + unit + ".candidate || { echo \"" + unit + " candidate is not green\"; exit 1; }\necho ok\n"
		if e := os.WriteFile(filepath.Join(root, "test-"+unit+".sh"), []byte(test), 0o700); e != nil {
			t.Fatal(e)
		}
	}
	binary := filepath.Join(t.TempDir(), "codex")
	script := `#!/bin/sh
case "$*" in
 *--version*) echo 'codex-cli 0.163.0-alpha.10.2';exit;;
 *--help*) echo '--no-daemon --ask-for-approval --sandbox --ignore-user-config --ephemeral --json --color --cd --output-schema --output-last-message';exit;;
esac
while [ $# -gt 0 ];do case "$1" in --cd) shift;work=$1;; --output-last-message) shift;result=$1;; esac;shift;done
cd "$work" || exit 1
prompt=$(cat)
unit=a
case "$prompt" in *UNIT_B*) unit=b;; esac
printf 'call\n' >>"$unit.calls"
printf green >"$unit.candidate"
if [ "$unit" = b ];then
 printf red >b.candidate
 case "$prompt" in *'UNTRUSTED CHECK FEEDBACK'*) printf green >b.candidate;; esac
fi
printf '{"summary":"%s.candidate","artifacts":[]}' "$unit" >"$result"
`
	if e := os.WriteFile(binary, []byte(script), 0o700); e != nil {
		t.Fatal(e)
	}
	var doc strings.Builder
	doc.WriteString("schema_version: 0\nid: demo-b\nunits: [a, b]\ninputs: {}\nnodes:\n")
	for _, unit := range []string{"a", "b"} {
		fmt.Fprintf(&doc, `  %[1]s:
    type: agent
    config: {adapter: codex, workspace: %[2]q, task: UNIT_%[3]s, allowed_paths: ["%[1]s.candidate"]}
    outputs:
      summary: {type: string, required: true}
    loop:
      max_attempts: 3
      gate:
        inputs:
          candidate: {type: string, required: true}
        config: {check_id: test-%[1]s, kind: test_command, input: candidate, command: /bin/sh, args: [test-%[1]s.sh], cwd: %[2]q, side_effects: none}
      bindings:
        - {from: candidate.outputs.summary, to: gate.inputs.candidate}
`, unit, root, strings.ToUpper(unit))
	}
	doc.WriteString(`  join:
    type: shell
    config: {command: /usr/bin/printf, args: ["joined"]}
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
`)
	path := filepath.Join(t.TempDir(), "demo-b.yaml")
	if e := os.WriteFile(path, []byte(doc.String()), 0o600); e != nil {
		t.Fatal(e)
	}
	var out, errout bytes.Buffer
	if code := runCommand(context.Background(), []string{"run", path, "--adapter", "codex", "--codex-bin", binary, "--json"}, &out, &errout); code != 0 {
		t.Fatalf("code %d: %s %s", code, &out, &errout)
	}
	for unit, want := range map[string]int{"a": 1, "b": 2} {
		calls, e := os.ReadFile(filepath.Join(root, unit+".calls"))
		if e != nil {
			t.Fatal(e)
		}
		if got := bytes.Count(calls, []byte("call\n")); got != want {
			t.Fatalf("unit %s agent started %d times, want %d", unit, got, want)
		}
	}
	var result struct {
		Events  []events.Event `json:"events"`
		Outputs []cliOutput    `json:"outputs"`
	}
	if e := json.Unmarshal(out.Bytes(), &result); e != nil {
		t.Fatal(e, out.String())
	}
	assertDemoBEvents(t, result.Events)
	if len(result.Outputs) != 1 || fmt.Sprint(result.Outputs[0].Value) != "joined" {
		t.Fatal(result.Outputs)
	}
}

func assertDemoBEvents(t *testing.T, evs []events.Event) {
	t.Helper()
	var envelopes = map[string][]events.ReturnEnvelopePayload{}
	var redChecks []events.GateCheckPayload
	joins := 0
	for _, ev := range evs {
		switch p := ev.Payload.(type) {
		case events.ReturnEnvelopePayload:
			envelopes[ev.NodeID] = append(envelopes[ev.NodeID], p)
		case events.GateCheckPayload:
			if p.Verdict != "green" && ev.NodeID == "b" {
				redChecks = append(redChecks, p)
			}
		}
		if ev.Type == events.NodeStarted && ev.NodeID == "join" {
			joins++
		}
	}
	if len(envelopes["a"]) != 1 || envelopes["a"][0].Verdict != "green" {
		t.Fatalf("unit a envelopes: %+v", envelopes["a"])
	}
	b := envelopes["b"]
	if len(b) != 2 || b[0].Verdict == "green" || b[1].Verdict != "green" {
		t.Fatalf("unit b envelopes: %+v", b)
	}
	red := b[0]
	if red.Reason == "" || len(red.Evidence) == 0 || len(red.IntendedScope) == 0 || red.CheckID != "test-b" {
		t.Fatalf("red envelope lacks reason, evidence or scope: %+v", red)
	}
	if len(redChecks) != 1 || redChecks[0].Reason == "" || len(redChecks[0].Evidence) == 0 {
		t.Fatalf("red check: %+v", redChecks)
	}
	if code := redChecks[0].Evidence[0].ExitCode; code == nil || *code == 0 {
		t.Fatalf("the test did not reject by a non-zero exit: %+v", redChecks[0].Evidence)
	}
	if joins != 1 {
		t.Fatalf("downstream node started %d times, want 1", joins)
	}
}
