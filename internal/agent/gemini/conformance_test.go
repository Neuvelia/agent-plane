//go:build darwin || linux

package gemini

import (
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/adaptertest"
)

// roadmap: F1.1-AC3
func TestCLIConformance(t *testing.T) {
	const (
		final    = `{"type":"result","status":"success"}`
		extended = `{"type":"init","vendor_new":{"a":[1]}}`
		future   = `{"type":"vendor_future_record","payload":{"nested":true}}`
		finalNew = `{"type":"result","status":"success","vendor_new":1}`
		failure  = `{"type":"result","status":"error","error":{"type":"x","message":"` + adaptertest.VendorSecret + `"}}`
	)
	answerNew := `{"vendor_new":{"a":1},` + recAnswer[1:]
	adaptertest.RunCLIConformance(t, adaptertest.CLIFixture{
		New: func(t *testing.T, body string) (agent.AgentAdapter, string) {
			return Adapter{Workspaces: testWorkspaces{}, configBoundary: tempRoot(t), Binary: fake(t, body)}, repo(t)
		},
		Success:       adaptertest.Emit(recInit, recAnswer, final),
		UnknownFields: adaptertest.Emit(extended, future, answerNew, finalNew),
		VendorError:   adaptertest.Emit(recInit, recAnswer, failure),
		Truncated:     adaptertest.Emit(recInit, recAnswer) + adaptertest.Truncate(final),
		Unterminated:  adaptertest.Emit(recInit, recAnswer),
		// No run of the real CLI is recorded, so streaming is unknown; no
		// schema is passed and no usage is read (ADR-0109).
		Claims:    adaptertest.Claims{StructuredOutput: new(false), UsageReporting: new(false)},
		WithUsage: adaptertest.Emit(recInit, recAnswer, `{"type":"result","status":"success","stats":{"input_tokens":12,"output_tokens":3}}`),
	})
}
