//go:build darwin || linux

package opencode

import (
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/adaptertest"
)

// roadmap: F1.1-AC3
func TestCLIConformance(t *testing.T) {
	const (
		final    = `{"type":"step_finish","part":{"type":"step-finish","reason":"stop"}}`
		future   = `{"type":"vendor_future_record","part":{"nested":true}}`
		finalNew = `{"type":"step_finish","vendor_new":1,"part":{"type":"step-finish","reason":"stop","vendor_new":2}}`
	)
	startNew := `{"vendor_new":{"a":1},` + recStart[1:]
	answerNew := `{"vendor_new":{"a":1},` + recAnswer[1:]
	failure := `{"type":"error","error":{"name":"APIError","data":{"message":"` + adaptertest.VendorSecret + `"}}}`
	adaptertest.RunCLIConformance(t, adaptertest.CLIFixture{
		New: func(t *testing.T, body string) (agent.AgentAdapter, string) {
			return newAdapter(t, fake(t, body)), repo(t)
		},
		Success:       adaptertest.Emit(recStart, recAnswer, final),
		UnknownFields: adaptertest.Emit(startNew, future, answerNew, finalNew),
		VendorError:   adaptertest.Emit(recStart, recAnswer, failure, final),
		Truncated:     adaptertest.Emit(recStart, recAnswer) + adaptertest.Truncate(final),
		Unterminated:  adaptertest.Emit(recStart, recAnswer),
		// No run of the real CLI is recorded, so streaming is unknown; no
		// schema is passed and no usage is read (ADR-0109).
		Claims:    adaptertest.Claims{StructuredOutput: new(false), UsageReporting: new(false)},
		WithUsage: adaptertest.Emit(recStart, recAnswer, `{"type":"step_finish","part":{"type":"step-finish","reason":"stop","tokens":{"input":12,"output":3},"cost":0.5}}`),
	})
}
