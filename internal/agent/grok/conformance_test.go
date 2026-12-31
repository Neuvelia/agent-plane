//go:build darwin || linux

package grok

import (
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/adaptertest"
)

func TestCLIConformance(t *testing.T) {
	const (
		final    = `{"type":"result","subtype":"success","is_error":false,"structured_output":{"summary":"done","artifacts":[{"ref":"artifact:report","name":"report"}]}}`
		extended = `{"type":"system","subtype":"init","vendor_new":{"a":[1]}}`
		future   = `{"type":"vendor_future_record","payload":{"nested":true}}`
		textNew  = `{"type":"assistant","vendor_new":1,"message":{"id":"m1","vendor_new":2,"content":[{"type":"text","text":"public note","vendor_new":3}]}}`
	)
	finalNew := `{"vendor_new":{"a":1},` + final[1:]
	failure := `{"type":"result","subtype":"success","is_error":true,"result":"` + adaptertest.VendorSecret + `","structured_output":{"summary":"done","artifacts":[{"ref":"artifact:report","name":"report"}]}}`
	adaptertest.RunCLIConformance(t, adaptertest.CLIFixture{
		New: func(t *testing.T, body string) (agent.AgentAdapter, string) {
			return Adapter{configBoundary: tempRoot(t), Workspaces: testWorkspaces{}, Binary: fake(t, body)}, repo(t)
		},
		Success:       adaptertest.Emit(recInit, recText, final),
		UnknownFields: adaptertest.Emit(extended, future, textNew, finalNew),
		VendorError:   adaptertest.Emit(recInit, recText, failure),
		Truncated:     adaptertest.Emit(recInit, recText) + adaptertest.Truncate(final),
		Unterminated:  adaptertest.Emit(recInit, recText),
	})
}
