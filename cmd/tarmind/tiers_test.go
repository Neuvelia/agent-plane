package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/api"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// F1.6b section A through the CLI, with a fake Codex and a fake Claude Code.

// tierFixture is a Git workspace whose Gate is green when the candidate file
// equals "green", with fake CLIs: codex always writes "red", claude writes
// claudeWrites.
type tierFixture struct {
	workspace     string
	codex, claude string
}

func newTierFixture(t *testing.T, claudeWrites string) tierFixture {
	t.Helper()
	testenv.RequireDarwinOrLinux(t, "the Claude Code adapter")
	testenv.RequireExecutable(t, "/usr/bin/git")
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "base"}} {
		c := exec.Command("/usr/bin/git", args...)
		c.Dir = workspace
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	bin := t.TempDir()
	f := tierFixture{workspace: workspace, codex: filepath.Join(bin, "codex"), claude: filepath.Join(bin, "claude")}
	writeFixtureFile(t, filepath.Join(workspace, "expected"), "green", 0o600)
	writeFixtureFile(t, f.codex, `#!/bin/sh
case "$*" in
 *--version*) echo 'codex-cli 0.163.0-alpha.10.2';exit;;
 *--help*) echo '--no-daemon --ask-for-approval --sandbox --ignore-user-config --ephemeral --json --color --cd --output-schema --output-last-message';exit;;
esac
while [ $# -gt 0 ];do case "$1" in --cd) shift;work=$1;; --output-last-message) shift;result=$1;; esac;shift;done
cd "$work" || exit 1
cat >/dev/null
printf red >candidate
printf '{"summary":"candidate","artifacts":[]}' >"$result"
`, 0o700)
	writeFixtureFile(t, f.claude, "#!/bin/sh\ncase \"$*\" in\n *--version*) echo '2.1.332 (Claude Code)'; exit;;\n *--help*) echo '"+fakeClaudeHelp+"'; exit;;\nesac\ncat >/dev/null\nprintf "+claudeWrites+" >candidate\n"+
		`printf '%s\n' '{"type":"system","subtype":"init"}'`+"\n"+
		`printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"structured_output":{"summary":"candidate","artifacts":[]}}'`+"\n", 0o700)
	return f
}

func writeFixtureFile(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

// graph writes a ladder of cheap Codex attempts and one Claude attempt. extra
// is added to the node's config as " key: value," text.
func (f tierFixture) graph(t *testing.T, codexAttempts int, extra string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "graph.yaml")
	writeFixtureFile(t, path, fmt.Sprintf(`schema_version: 0
id: ladder
inputs: {}
nodes:
  work:
    type: agent
    config: {%s workspace: %q, task: correct candidate, allowed_paths: [candidate]}
    outputs: {summary: {type: string, required: true}}
    loop:
      max_attempts: %d
      tiers:
        - {adapter: codex, attempts: %d}
        - {adapter: claude, attempts: 1}
      gate:
        inputs: {actual: {type: string, required: true}}
        config: {check_id: compare, kind: test_command, cwd: %q, command: /usr/bin/diff, args: [candidate, expected], side_effects: none, input: actual}
      bindings: [{from: candidate.outputs.summary, to: gate.inputs.actual}]
edges: []
outputs: {}
`, extra, f.workspace, codexAttempts+1, codexAttempts, f.workspace), 0o600)
	return path
}

func (f tierFixture) flags() []string {
	return []string{"--adapter", "codex", "--codex-bin", f.codex, "--adapter", "claude", "--claude-bin", f.claude}
}

func (tierFixture) runJSON(t *testing.T, graphPath string, flags ...string) (int, []events.AttemptStartedPayload, string) {
	t.Helper()
	var out, errout bytes.Buffer
	code := runCommand(context.Background(), append([]string{"run", graphPath, "--json"}, flags...), &out, &errout)
	var doc struct {
		Events []events.Event `json:"events"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("code=%d %v stdout=%s stderr=%s", code, err, &out, &errout)
	}
	var starts []events.AttemptStartedPayload
	for _, e := range doc.Events {
		if p, ok := e.Payload.(events.AttemptStartedPayload); ok {
			starts = append(starts, p)
		}
	}
	return code, starts, out.String()
}

// The ladder half of F1.6b-AC1 (its `model` tier does not exist yet).
//
// roadmap: F1.6b-AC1
func TestCLILadderExhaustsWithExitFour(t *testing.T) {
	f := newTierFixture(t, "red")
	code, starts, out := f.runJSON(t, f.graph(t, 2, ""), f.flags()...)
	if code != exitRun || !strings.Contains(out, `"needs_intervention"`) {
		t.Fatalf("code=%d %s", code, out)
	}
	if len(starts) != 3 || starts[0].Tier != 1 || starts[1].Tier != 1 || starts[2].Tier != 2 {
		t.Fatalf("starts = %+v", starts)
	}
}

// roadmap: F1.6b-AC2
func TestCLILadderEscalatesOnIdenticalEvidenceToTheNextAdapter(t *testing.T) {
	f := newTierFixture(t, "green")
	code, starts, out := f.runJSON(t, f.graph(t, 3, ""), f.flags()...)
	if code != exitOK || !strings.Contains(out, `"adapter_id":"claude"`) {
		t.Fatalf("code=%d %s", code, out)
	}
	want := events.AttemptStartedPayload{Number: 3, MaxAttempts: 4, Tier: 2, Adapter: "claude", EscalationReason: events.EscalationIdenticalEvidence}
	if len(starts) != 3 || starts[2] != want {
		t.Fatalf("starts = %+v, want the third to be %+v", starts, want)
	}
}

func TestCLIWatchNamesTheTier(t *testing.T) {
	f := newTierFixture(t, "green")
	var out, errout bytes.Buffer
	code := runCommand(context.Background(), append([]string{"run", f.graph(t, 3, ""), "--watch"}, f.flags()...), &out, &errout)
	if code != exitOK || !strings.Contains(errout.String(), "attempt 1/4 started (tier 1, codex): ") || !strings.Contains(errout.String(), "attempt 3/4 started (tier 2, claude, identical_evidence): ") {
		t.Fatalf("code=%d stderr=%s", code, &errout)
	}
}

func TestCLILadderNeedsEveryTierRegisteredBeforeTheFirstAttempt(t *testing.T) {
	f := newTierFixture(t, "green")
	code, starts, out := f.runJSON(t, f.graph(t, 2, ""), "--adapter", "codex", "--codex-bin", f.codex)
	if code == exitOK || len(starts) != 0 || !strings.Contains(out, "loop.tiers[1] adapter") || strings.Contains(out, "run_started") {
		t.Fatalf("code=%d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(f.workspace, "candidate")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the first tier ran before every tier was checked")
	}
}

// The node's environment_refs reach every tier, so ADR-0058 applies without a
// config.adapter too.
func TestCLILadderEnvironmentRefsRequireRedaction(t *testing.T) {
	f := newTierFixture(t, "green")
	t.Setenv("AP_AGENTENV_SET", agentEnvSecret)
	path := f.graph(t, 2, "environment_refs: [AP_AGENTENV_SET],")
	var out, errout bytes.Buffer
	code := runCommand(context.Background(), append([]string{"run", path}, f.flags()...), &out, &errout)
	output := out.String() + errout.String()
	if code != exitUsage || !strings.Contains(output, "AP_AGENTENV_SET") || strings.Contains(output, agentEnvSecret) {
		t.Fatalf("code=%d output=%s", code, output)
	}
	if code, _, out := f.runJSON(t, path, append(f.flags(), "--redact-env", "AP_AGENTENV_SET")...); code != exitOK {
		t.Fatalf("code=%d %s", code, out)
	}
}

func TestUnknownTierAdapterStopsTheRunAsAValidationError(t *testing.T) {
	f := newTierFixture(t, "green")
	text, err := os.ReadFile(f.graph(t, 2, ""))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "graph.yaml")
	writeFixtureFile(t, path, strings.Replace(string(text), "adapter: claude", "adapter: model", 1), 0o600)
	code, _, out := f.runJSON(t, path, f.flags()...)
	if code != exitGraph || !strings.Contains(out, tierAdapterCode) || !strings.Contains(out, "nodes.work.loop.tiers[1].adapter") || strings.Contains(out, "run_started") {
		t.Fatalf("code=%d %s", code, out)
	}
}

func TestServeStartChecksCoverEveryTierAdapter(t *testing.T) {
	def := &graph.Definition{Nodes: map[string]graph.NodeDefinition{"work": {Type: "agent", Config: graph.NodeConfig{}, Loop: &graph.LoopDefinition{
		Tiers: []graph.LoopTier{{Adapter: "probe-a", Attempts: 1}, {Adapter: "probe-b", Attempts: 1}, {Adapter: "probe-a", Attempts: 1}},
	}}}}
	probe := probeAdapter{id: "probe-a", detect: func(context.Context) (agent.CapabilityReport, error) { return availableReport(), nil }}
	err := refuseUnregisteredAdapters(def, serveAdapters{built: map[agent.AdapterID]agent.AgentAdapter{"probe-a": probe}})
	var refusal *api.StartError
	if !errors.As(err, &refusal) || refusal.Code != adapterNotRegisteredCode || !strings.Contains(refusal.Message, "probe-b") || strings.Join(refusal.Nodes, ",") != "work" {
		t.Fatalf("error %#v", err)
	}
	if nodes := nodesByAdapter(def)["probe-a"]; len(nodes) != 1 {
		t.Fatalf("nodes of a repeated adapter = %v, want one entry", nodes)
	}
}

func TestServeRefusalNamesANodeOnceWhenSeveralTierAdaptersFail(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "adapter detection")
	def := &graph.Definition{Nodes: map[string]graph.NodeDefinition{"work": {Type: "agent", Config: graph.NodeConfig{}, Loop: &graph.LoopDefinition{
		Tiers: []graph.LoopTier{{Adapter: "probe-a", Attempts: 1}, {Adapter: "probe-b", Attempts: 1}},
	}}}}
	missing := func(context.Context) (agent.CapabilityReport, error) { return agent.CapabilityReport{}, nil }
	unavailable := serveAdapters{built: map[agent.AdapterID]agent.AgentAdapter{
		"probe-a": probeAdapter{id: "probe-a", detect: missing},
		"probe-b": probeAdapter{id: "probe-b", detect: missing},
	}}
	for name, err := range map[string]error{
		"unregistered": refuseUnregisteredAdapters(def, serveAdapters{}),
		"unavailable":  refuseUnavailableAdapters(context.Background(), def, unavailable),
	} {
		var refusal *api.StartError
		if !errors.As(err, &refusal) || strings.Join(refusal.Nodes, ",") != "work" || !strings.Contains(refusal.Message, "probe-a") || !strings.Contains(refusal.Message, "probe-b") {
			t.Errorf("%s: error %#v", name, err)
		}
	}
}

// summary.json names the tier that accepted each node (F1.6b Observability). A
// rebuild from the log gives the same file, and `runs list --json` keeps its shape.
func TestCLISummaryNamesTheAcceptedTier(t *testing.T) {
	f := newTierFixture(t, "green")
	dir := filepath.Join(t.TempDir(), "runs")
	code, starts, out := f.runJSON(t, f.graph(t, 3, ""), append(f.flags(), "--store-dir", dir)...)
	if code != exitOK || len(starts) != 3 || starts[2].Tier != 2 {
		t.Fatalf("code=%d %+v %s", code, starts, out)
	}
	matches, err := filepath.Glob(filepath.Join(dir, "*", "summary.json"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("%v %v", err, matches)
	}
	live, err := os.ReadFile(matches[0])
	if err != nil || !strings.Contains(string(live), `"accepted_tiers":{"work":2}`) {
		t.Fatalf("%v %s", err, live)
	}
	if err := os.Remove(matches[0]); err != nil {
		t.Fatal(err)
	}
	var listOut, errout bytes.Buffer
	if code := runCommand(context.Background(), []string{"runs", "list", "--json", "--store-dir", dir}, &listOut, &errout); code != exitOK || strings.Contains(listOut.String(), "accepted_tiers") {
		t.Fatalf("code=%d %s %s", code, &listOut, &errout)
	}
	if rebuilt, err := os.ReadFile(matches[0]); err != nil || string(rebuilt) != string(live) {
		t.Fatalf("%v rebuilt %s, live %s", err, rebuilt, live)
	}
}
