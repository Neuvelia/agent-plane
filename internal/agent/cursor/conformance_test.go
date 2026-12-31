//go:build darwin || linux

package cursor

import (
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/adaptertest"
)

func TestCLIConformance(t *testing.T) {
	const (
		extended = `{"type":"system","subtype":"init","vendor_new":{"a":[1]}}`
		future   = `{"type":"vendor_future_record","payload":{"nested":true}}`
		textNew  = `{"type":"assistant","vendor_new":1,"message":{"role":"assistant","vendor_new":2,"content":[{"type":"text","text":"public note","vendor_new":3}]}}`
	)
	finalNew := `{"vendor_new":{"a":1},` + recResult[1:]
	// The successful final record, flagged as an error.
	failure := `{"vendor_new":"` + adaptertest.VendorSecret + `",` + strings.Replace(recResult[1:], `"is_error":false`, `"is_error":true`, 1)
	adaptertest.RunCLIConformance(t, adaptertest.CLIFixture{
		New: func(t *testing.T, body string) (agent.AgentAdapter, string) {
			return Adapter{configBoundary: tempRoot(t), Workspaces: testWorkspaces{}, Binary: fake(t, body)}, repo(t)
		},
		Success:       adaptertest.Emit(recInit, recText, recResult),
		UnknownFields: adaptertest.Emit(extended, future, textNew, finalNew),
		VendorError:   adaptertest.Emit(recInit, recText, failure),
		Truncated:     adaptertest.Emit(recInit, recText) + adaptertest.Truncate(recResult),
		Unterminated:  adaptertest.Emit(recInit, recText),
	})
}
