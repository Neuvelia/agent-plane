package main

import (
	"context"
	"strings"
	"testing"
)

const humanGateMissing = "E_POLICY_HUMAN_GATE_MISSING"

// F3.9d FR5: below the policy.human_gate_at threshold a graph validates and
// runs as it does without the key, and the threshold-only policy adds no
// W_POLICY_NOT_EVALUATED warning, since validation applies it in full. Run ids
// and durations differ between runs, so only the outcome is compared.
// roadmap: F3.9d-AC5
func TestGraphBelowHumanGateThresholdValidatesAndRunsAsWithout(t *testing.T) {
	without := graphFile(t, oneNode)
	below := graphFile(t, strings.Replace(oneNode, "inputs: {}\n", "inputs: {}\npolicy: {human_gate_at: L3}\n", 1))
	for _, args := range [][]string{{"graph", "validate"}, {"run"}} {
		codeWithout, _, stderrWithout := invoke(t, context.Background(), append(args, without)...)
		codeBelow, _, stderrBelow := invoke(t, context.Background(), append(args, below)...)
		if codeWithout != 0 || codeBelow != 0 || strings.Contains(stderrBelow, "POLICY") ||
			strings.Contains(stderrWithout, "Run succeeded") != strings.Contains(stderrBelow, "Run succeeded") {
			t.Fatalf("%v: without exit=%d stderr=%q; below exit=%d stderr=%q", args, codeWithout, stderrWithout, codeBelow, stderrBelow)
		}
	}
}

// A Shell producer is L2: at threshold L2 without a Human node downstream,
// both validate and run refuse the graph, naming the node and the key.
// roadmap: F3.9d-AC5
func TestGraphAtHumanGateThresholdWithoutHumanIsRefused(t *testing.T) {
	path := graphFile(t, strings.Replace(oneNode, "inputs: {}\n", "inputs: {}\npolicy: {human_gate_at: L2}\n", 1))
	for _, args := range [][]string{{"graph", "validate", path}, {"run", path}} {
		code, stdout, stderr := invoke(t, context.Background(), args...)
		output := stdout + stderr
		if code == 0 || !strings.Contains(output, humanGateMissing) ||
			!strings.Contains(output, `"work"`) || !strings.Contains(output, "policy.human_gate_at") {
			t.Fatalf("%v: exit=%d stdout=%q stderr=%q", args, code, stdout, stderr)
		}
	}
}
