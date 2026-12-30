//go:build linux || darwin

package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
)

// Both agents use the actual adapter with a stand-in executable. The second
// writes an unfinished edit before reporting its PID to the crash barrier.
//
// roadmap: F3.3-AC1, F3.3-AC2
func TestResumeRetriesOnlyTheUncertainIsolatedAgent(t *testing.T) {
	f := newIsolatedRun(t)
	source := sourceState(t, f)
	held := newHold(t)
	binary := isolatedAgentFixture(t, f, held)
	args := f.runArgs("--adapter", "codex", "--codex-bin", binary)
	id := killWhileNodesRun(t, f.store(), args, held)
	first := firstMerge(t, f, id)
	before := logBytes(t, f.store(), id)
	code, refused := resumeChild(t, f.store(), id, "--codex-bin", binary)
	if code != exitRun || refused.Error == nil || refused.Error.Code != resume.CodeUncertainNodes ||
		!slices.Equal(refused.Error.Nodes, []string{"b"}) {
		t.Fatalf("resume without retry: exit %d, error %+v", code, refused.Error)
	}
	if logBytes(t, f.store(), id) != before || len(f.worktrees(t)) != 1 {
		t.Fatal("refusal changed the log or discarded the abandoned worktree")
	}
	executed(t, f.marks, map[string]int{"a": 1, "b": 1})
	requireInterrupted(t, f.store(), id)

	code, done := resumeChild(t, f.store(), id, "--codex-bin", binary, "--retry", "b")
	if code != exitOK || done.Status != "succeeded" || done.RunID != id {
		t.Fatalf("resume with retry: exit %d, status %s, error %+v", code, done.Status, done.Error)
	}
	executed(t, f.marks, map[string]int{"a": 1, "b": 2})
	after := resumedEvents(t, f.store(), id)
	if position(after, events.NodeStarted, "a") >= 0 || position(after, events.WorkspaceIntegrated, "b") < 0 {
		t.Fatal("expected only the second agent to run and integrate after resume")
	}
	f.tree(t, id)
	if firstMerge(t, f, id) != first || sourceState(t, f) != source || len(f.worktrees(t)) != 0 {
		t.Fatal("retry replaced the kept integration, changed the source or left a worktree")
	}
	for _, node := range []string{"a", "b"} {
		if got := isolationGit(t, f.source, "show", f.ref(id)+":"+node+".txt"); got != node {
			t.Fatalf("integrated %s.txt = %q", node, got)
		}
	}
}

func isolatedAgentFixture(t *testing.T, f isolatedRun, held hold) string {
	t.Helper()
	writeText(t, f.graph, "schema_version: 0\nid: isolated-agents\nunits: [a, b]\ninputs: {}\nnodes:\n"+
		isolatedAgentNode(f.source, "a", "")+isolatedAgentNode(f.source, "b", "seen: {type: string, required: true}")+
		"edges: [{from: a.outputs.summary, to: b.inputs.seen}]\noutputs: {}\n")
	binary := filepath.Join(t.TempDir(), "codex")
	writeExecutable(t, binary, resumeCodexPrologue+fmt.Sprintf(`
set -eu
cd "$work"
marks=%q
case "$(cat)" in
 *UNIT_a*) unit=a ;;
 *UNIT_b*) unit=b ;;
 *) exit 1 ;;
esac
if [ "$unit" = b ] && [ ! -e "$marks/b" ]; then
 echo ran >>"$marks/b"
 printf abandoned >b.txt
 %s
 exit 1
fi
echo ran >>"$marks/$unit"
printf '%%s' "$unit" >>"$unit.txt"
printf '{"summary":"done","artifacts":[]}' >"$result"
`, f.marks, held.script()))
	return binary
}

func isolatedAgentNode(source, id, inputs string) string {
	return fmt.Sprintf(`  %[1]s:
    type: agent
    config: {adapter: codex, workspace: %[2]q, task: UNIT_%[1]s, allowed_paths: ["./"], isolation: worktree}
    inputs: {%[3]s}
    outputs: {summary: {type: string, required: true}}
    loop:
      max_attempts: 1
      gate:
        inputs: {candidate: {type: string, required: true}}
        config: {check_id: made-%[1]s, kind: test_command, input: candidate, command: /bin/sh, args: ["-c", "test -f %[1]s.txt"], cwd: %[2]q, side_effects: none}
      bindings:
        - {from: candidate.outputs.summary, to: gate.inputs.candidate}
`, id, source, inputs)
}
