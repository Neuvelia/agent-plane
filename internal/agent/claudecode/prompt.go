package claudecode

import (
	"agentplane/internal/agent"
	"agentplane/internal/agent/cliproc"
)

// buildPrompt lays out the shared stdin prompt (cliproc.BuildPrompt) with no
// trailer: the result shape is enforced by --json-schema.
func buildPrompt(in agent.AgentExecutionInput) (string, error) {
	return cliproc.BuildPrompt(in, "", fail)
}
