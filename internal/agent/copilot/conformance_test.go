//go:build darwin || linux

package copilot

import (
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/adaptertest"
)

// roadmap: F1.1-AC3
func TestCLIConformance(t *testing.T) {
	const (
		extended = `{"type":"session.start","data":{"sessionId":"s","vendor_new":{"a":[1]}},"vendor_new":1}`
		future   = `{"type":"vendor.future_record","data":{"nested":true}}`
		finalNew = `{"type":"session.idle","data":{"vendor_new":1},"vendor_new":2}`
		failure  = `{"type":"session.error","data":{"errorType":"x","message":"` + adaptertest.VendorSecret + `"}}`
	)
	answerNew := `{"vendor_new":{"a":1},` + recAnswer[1:]
	adaptertest.RunCLIConformance(t, adaptertest.CLIFixture{
		New: func(t *testing.T, body string) (agent.AgentAdapter, string) {
			return Adapter{configBoundary: tempRoot(t), Workspaces: testWorkspaces{}, Binary: fake(t, body)}, repo(t)
		},
		Success:       adaptertest.Emit(recInit, recAnswer, recResult),
		UnknownFields: adaptertest.Emit(extended, future, answerNew, finalNew),
		VendorError:   adaptertest.Emit(recInit, recAnswer, failure, recResult),
		Truncated:     adaptertest.Emit(recInit, recAnswer) + adaptertest.Truncate(recResult),
		Unterminated:  adaptertest.Emit(recInit, recAnswer),
		// No run of the real CLI is recorded, so streaming is unknown; no
		// schema is passed and no usage is read (ADR-0109).
		Claims:    adaptertest.Claims{StructuredOutput: new(false), UsageReporting: new(false)},
		WithUsage: adaptertest.Emit(recInit, recAnswer, recResult, `{"type":"assistant.usage","data":{"inputTokens":12,"outputTokens":3,"cost":0.5}}`),
	})
}
