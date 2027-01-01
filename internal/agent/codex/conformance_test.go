//go:build darwin || linux

package codex

import (
	"context"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/adaptertest"
)

// roadmap: F1.1-AC3
func TestCLIConformance(t *testing.T) {
	const (
		started = `{"type":"thread.started","thread_id":"s"}`
		done    = `{"type":"turn.completed"}`
		future  = `{"type":"vendor.future_record","payload":{"nested":true}}`
		itemNew = `{"type":"item.completed","vendor_new":1,"item":{"id":"i","type":"vendor_item","vendor_new":2}}`
		failure = `{"type":"turn.failed","error":"` + adaptertest.VendorSecret + `"}`
		answer  = `{"summary":"done","artifacts":[{"ref":"artifact:report","name":"report"}]}`
	)
	// Codex reads its final answer from the --output-last-message file, not
	// from the stream; `answered` is the fake CLI writing that file.
	answered := "printf '%s' '" + answer + "' >\"$result\"\n"
	adaptertest.RunCLIConformance(t, adaptertest.CLIFixture{
		New: func(t *testing.T, body string) (agent.AgentAdapter, string) {
			return Adapter{Workspaces: testWorkspaces{}, Binary: fake(t, body)}, repo(t)
		},
		Success:       adaptertest.Emit(started, done) + answered,
		UnknownFields: adaptertest.Emit(`{"type":"thread.started","vendor_new":{"a":[1]}}`, future, itemNew, done) + answered,
		VendorError:   adaptertest.Emit(started, failure) + answered,
		// The answer file is what Codex cuts short; see
		// TestCutStreamWithACompleteAnswerSucceeds for the stream alone.
		// Unterminated likewise fails only because no answer file is written,
		// not because Codex enforces stream termination.
		Truncated:    adaptertest.Emit(started) + adaptertest.Truncate(done) + "printf '%s' '" + answer[:len(answer)/2] + "' >\"$result\"\n",
		Unterminated: adaptertest.Emit(started),
		// A real run is recorded (docs/validation/F1.2-codex-smoke.md,
		// F1.7-real-codex-demo.md); no usage is read (ADR-0109).
		Claims:    adaptertest.Claims{Streaming: new(true), StructuredOutput: new(true), UsageReporting: new(false)},
		WithUsage: adaptertest.Emit(started, `{"type":"turn.completed","usage":{"input_tokens":12,"output_tokens":3}}`) + answered,
	})
}

// Current behaviour, not the shared contract: the Codex adapter does not
// require turn.completed, so a stream cut short does not fail a run whose
// --output-last-message file is complete and whose CLI exits zero.
func TestCutStreamWithACompleteAnswerSucceeds(t *testing.T) {
	const answer = `{"summary":"done","artifacts":[]}`
	body := adaptertest.Truncate(`{"type":"turn.completed"}`) + "printf '%s' '" + answer + "' >\"$result\"\n"
	a := Adapter{Workspaces: testWorkspaces{}, Binary: fake(t, body)}
	out, err := a.Execute(context.Background(), agent.AgentExecutionInput{Workspace: repo(t), Task: "work"})
	if err != nil || out.Summary != "done" {
		t.Fatalf("output = %+v, %v", out, err)
	}
}
