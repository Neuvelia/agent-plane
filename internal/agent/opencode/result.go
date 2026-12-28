package opencode

import (
	"encoding/json"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

// parseOutput validates the final assistant message, which progress.go rebuilds from the
// text records of the last step (the stream has no result record), which must be exactly one JSON
// object meeting the shared {summary, artifacts} contract
// (cliproc.ResultContract). There is no schema flag to lean on, so this is
// the only check.
func parseOutput(raw json.RawMessage) (agent.AgentExecutionOutput, error) {
	return cliproc.ResultContract{
		MaxBytes: maxRecord,
		Missing:  "final message is missing or not exactly one unambiguous JSON object",
		Fields:   "final message requires exact summary and artifacts fields",
		Fail:     fail,
	}.Parse(raw)
}
