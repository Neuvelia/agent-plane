package claudecode

import (
	"encoding/json"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

// parseOutput validates the `structured_output` value of the final result
// record against the shared {summary, artifacts} contract
// (cliproc.ResultContract). Usage and raw metadata stay absent (plan D9).
func parseOutput(raw json.RawMessage) (agent.AgentExecutionOutput, error) {
	return cliproc.ResultContract{
		MaxBytes: maxRecord,
		Missing:  "final structured output is missing or not unambiguous JSON",
		Fields:   "final structured output requires exact summary and artifacts fields",
		Fail:     fail,
	}.Parse(raw)
}
