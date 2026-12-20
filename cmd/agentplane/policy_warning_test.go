package main

import (
	"context"
	"strings"
	"testing"
)

const policyNotEvaluated = "W_POLICY_NOT_EVALUATED"

// Owner decision D1 of #330 (option A): until F3.9a T4, graph validate and run
// both warn once that a declared policy is not evaluated; the run still runs.
func TestDeclaredPolicyWarnsOnValidateAndRun(t *testing.T) {
	path := graphFile(t, strings.Replace(oneNode, "inputs: {}\n", "inputs: {}\npolicy: {mode: enforce, defaults: {network: off}}\n", 1))
	for _, args := range [][]string{{"graph", "validate", path}, {"run", path}} {
		code, _, stderr := invoke(t, context.Background(), args...)
		if code != 0 || strings.Count(stderr, policyNotEvaluated) != 1 ||
			!strings.Contains(stderr, "policy is parsed but not evaluated yet (F3.9a T4)") {
			t.Fatalf("%v: exit=%d stderr=%q", args, code, stderr)
		}
	}
}

func TestGraphWithoutPolicyHasNoPolicyWarningOnValidateAndRun(t *testing.T) {
	path := graphFile(t, oneNode)
	for _, args := range [][]string{{"graph", "validate", path}, {"run", path}} {
		code, _, stderr := invoke(t, context.Background(), args...)
		if code != 0 || strings.Contains(stderr, policyNotEvaluated) {
			t.Fatalf("%v: exit=%d stderr=%q", args, code, stderr)
		}
	}
}
