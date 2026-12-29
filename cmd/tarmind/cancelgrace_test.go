package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/shell"
)

func TestCancelGraceIsValidated(t *testing.T) {
	for _, grace := range []time.Duration{0, -time.Second, maxCancelGrace + time.Second} {
		if err := validateCancelGrace(grace); err == nil || !strings.Contains(err.Error(), "--cancel-grace") {
			t.Errorf("grace %s: err = %v, want a --cancel-grace error", grace, err)
		}
	}
	for _, grace := range []time.Duration{time.Millisecond, 5 * time.Second, maxCancelGrace} {
		if err := validateCancelGrace(grace); err != nil {
			t.Errorf("grace %s rejected: %v", grace, err)
		}
	}
}

func TestRunAndServeRejectABadCancelGrace(t *testing.T) {
	for _, command := range [][]string{{"run", "g.yaml"}, {"serve"}} {
		for _, value := range []string{"0s", "-3s", "99h", "soon"} {
			var out, errout bytes.Buffer
			code := runCommand(context.Background(), append(append([]string{}, command...), "--cancel-grace", value), &out, &errout)
			if code != exitUsage {
				t.Errorf("%v --cancel-grace %s: exit %d, want %d (stderr %q)", command, value, code, exitUsage, errout.String())
			}
			if out.Len() != 0 {
				t.Errorf("%v --cancel-grace %s: stdout must stay empty, got %q", command, value, out.String())
			}
		}
	}
}

// The grace and the escalation channel of the command reach the policy every
// executor uses, and the abandon bound is the grace plus 2 s so a process is
// killed before its executor is abandoned (ADR-0028).
// roadmap: F3.4-AC1
func TestTerminationCarriesGraceEscalationAndAbandonBound(t *testing.T) {
	escalate := make(chan struct{})
	term, err := parseTermination(1500*time.Millisecond, escalate)
	if err != nil {
		t.Fatal(err)
	}
	policy := term.policy()
	if policy.Grace != 1500*time.Millisecond || policy.Escalate == nil {
		t.Fatalf("policy = %+v", policy)
	}
	if got, want := term.limits().AbandonBound, 3500*time.Millisecond; got != want {
		t.Fatalf("AbandonBound = %s, want grace+2s = %s", got, want)
	}
	if got := term.drainBound(); got <= term.limits().AbandonBound {
		t.Fatalf("drain bound %s must exceed the abandon bound %s", got, term.limits().AbandonBound)
	}
}

// Every adapter row, the Shell executor and the composed executor stop their
// process trees by the command's policy.
// roadmap: F3.4-AC1
func TestPolicyReachesEveryExecutorAndAdapter(t *testing.T) {
	policy := proctree.Policy{Grace: 1234 * time.Millisecond, Escalate: make(chan struct{})}
	for _, row := range adaptersFor("", policy) {
		binary := filepath.Join(t.TempDir(), "bin")
		got := reflect.ValueOf(row.adapter(binary)).FieldByName("Termination")
		if !got.IsValid() || got.Interface().(proctree.Policy) != policy {
			t.Errorf("adapter %s does not carry the policy", row.id)
		}
		if row.option != nil {
			got := reflect.ValueOf(row.runAdapter(binary, "p/m")).FieldByName("Termination")
			if !got.IsValid() || got.Interface().(proctree.Policy) != policy {
				t.Errorf("adapter %s with its option does not carry the policy", row.id)
			}
		}
	}
	shellGraph := &graph.Definition{Nodes: map[string]graph.NodeDefinition{"a": {Type: "shell"}}}
	if exec, ok := selectExecutor(shellGraph, nil, policy, processRecorders{}).(shell.Executor); !ok || exec.Policy != policy {
		t.Errorf("plain Shell executor policy = %+v", exec.Policy)
	}
	mixed := &graph.Definition{Nodes: map[string]graph.NodeDefinition{"a": {Type: "gate"}}}
	if exec, ok := selectExecutor(mixed, nil, policy, processRecorders{}).(nodeExecutor); !ok || exec.policy != policy {
		t.Errorf("composed executor policy = %+v", exec.policy)
	}
}

func TestInstalledAdaptersKeepTheDefaultPolicy(t *testing.T) {
	for _, row := range installedAdapters() {
		got := reflect.ValueOf(row.adapter(filepath.Join(os.TempDir(), "bin"))).FieldByName("Termination")
		if got.IsValid() && got.Interface().(proctree.Policy) != (proctree.Policy{}) {
			t.Errorf("adapter %s: default table must use the zero policy", row.id)
		}
	}
}
