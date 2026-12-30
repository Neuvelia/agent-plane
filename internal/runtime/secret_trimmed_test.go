package runtime_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// A value is often stored with a space or a line ending that the program that
// reads it drops. The value without it is masked and searched for as well.

const storedAround = " " + deliveredCanary + "\r"

// roadmap: F3.8-AC9
func TestAgentOutputHoldingItsSecretWithoutSurroundingWhiteSpaceIsNotAccepted(t *testing.T) {
	exec := newEchoAgent(map[string][]agentOutputs{"work": {{"summary": text("key " + deliveredCanary + ".")}}})
	var sink []events.Event
	options := deliveryOptions(mapResolver{"env/WORK_LOGIN": storedAround, "env/SECOND_LOGIN": otherCanary}, &sink)
	def := echoChain(t, holder(t, "summary", "string"), "summary", "")
	result, err := runtime.Run(context.Background(), def, nil, exec, options)
	if err != nil {
		t.Fatal(err)
	}
	requireRefusedOutput(t, echoRun{result: result, events: sink, kept: &outputKeeper{}}, exec, `output "summary"`, "login", "LOGIN_KEY")
}

func TestShellEvidenceIsMaskedWithoutTheValuesSurroundingWhiteSpace(t *testing.T) {
	var sink []events.Event
	resolver := mapResolver{"env/GITHUB_TOKEN": storedAround}
	scanner := &fakeScanner{report: leakReport("out/" + deliveredCanary + ".txt")}
	options := deliveryOptions(resolver, &sink)
	options.WorkspaceScanner = scanner
	def := singleGrantedShell()
	result, err := runtime.Run(context.Background(), def, nil, &recordingExecutor{}, options)
	if err != nil || result.State != run.RunSucceeded {
		t.Fatalf("state = %s, err = %v", result.State, err)
	}
	got := scanRun{result: result, events: sink}
	got.requireNoSecretForms(t, deliveredCanary)
	checks := got.secretChecks()
	if len(checks) != 1 || !strings.HasPrefix(checks[0].Evidence[0].Path, "out/") {
		t.Fatalf("secret checks = %+v", checks)
	}
	var logged string
	for _, e := range sink {
		if p, ok := e.Payload.(events.LogChunkPayload); ok {
			logged += string(p.Data)
		}
	}
	if !strings.HasPrefix(logged, "child saw ") || !strings.HasSuffix(logged, "\n") {
		t.Errorf("ordinary text around the value changed: %q", logged)
	}
	// The scanner is handed the value as it is stored.
	if value := scanner.scanned[0][0].Value().Reveal(); value != storedAround {
		t.Errorf("scan target has %d bytes, want %d", len(value), len(storedAround))
	}
}
