//go:build darwin || linux

package cursor

import (
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/adaptertest"
)

func TestCLIConformance(t *testing.T) {
	const (
		extended = `{"type":"system","subtype":"init","vendor_new":{"a":[1]}}`
		future   = `{"type":"vendor_future_record","payload":{"nested":true}}`
		textNew  = `{"type":"assistant","vendor_new":1,"message":{"role":"assistant","vendor_new":2,"content":[{"type":"text","text":"public note","vendor_new":3}]}}`
		failure  = `{"type":"result","subtype":"error","is_error":true,"result":"` + adaptertest.VendorSecret + `"}`
	)
	finalNew := `{"vendor_new":{"a":1},` + recResult[1:]
	adaptertest.RunCLIConformance(t, adaptertest.CLIFixture{
		New: func(t *testing.T, body string) (agent.AgentAdapter, string) {
			return Adapter{configBoundary: tempRoot(t), Workspaces: testWorkspaces{}, Binary: fake(t, body)}, repo(t)
		},
		Success:       adaptertest.Emit(recInit, recText, recResult),
		UnknownFields: adaptertest.Emit(extended, future, textNew, finalNew),
		VendorError:   adaptertest.Emit(recInit, failure),
		Truncated:     adaptertest.Emit(recInit, recText) + adaptertest.Truncate(recResult),
		Unterminated:  adaptertest.Emit(recInit, recText),
	})
}
