package main

import (
	"agentplane/internal/agent"
	"agentplane/internal/agent/claudecode"
	"agentplane/internal/agent/copilot"
	"agentplane/internal/agent/cursor"
	"agentplane/internal/agent/gemini"
	"agentplane/internal/agent/grok"
	"agentplane/internal/agent/opencode"
)

// The constructors below build the installed CLI adapters of the adapter
// table. Each gets the shared gitEvidence port with guard as its Git
// control-file guard; a nil guard fails closed in gitEvidence.GitGuard.

// newClaudeAdapter builds the installed Claude Code adapter for binary.
func newClaudeAdapter(binary string, guard gitGuardFactory) claudecode.Adapter {
	return claudecode.Adapter{Binary: binary, Workspaces: gitEvidence{guard: guard}}
}

// newCursorAdapter builds the installed Cursor CLI adapter for binary, with the
// real user home.
func newCursorAdapter(binary string, guard gitGuardFactory) cursor.Adapter {
	return cursor.Adapter{Binary: binary, Workspaces: gitEvidence{guard: guard}, UserHome: realUserHome()}
}

// newGeminiAdapter builds the installed Gemini CLI adapter for binary, with the
// real user home.
func newGeminiAdapter(binary string, guard gitGuardFactory) gemini.Adapter {
	return gemini.Adapter{Binary: binary, Workspaces: gitEvidence{guard: guard}, UserHome: realUserHome()}
}

// newGrokAdapter builds the installed Grok Build adapter for binary, with the
// real user home.
func newGrokAdapter(binary string, guard gitGuardFactory) grok.Adapter {
	return grok.Adapter{Binary: binary, Workspaces: gitEvidence{guard: guard}, UserHome: realUserHome()}
}

// newCopilotAdapter builds the installed Copilot CLI adapter for binary, with
// the real user home.
func newCopilotAdapter(binary string, guard gitGuardFactory) copilot.Adapter {
	return copilot.Adapter{Binary: binary, Workspaces: gitEvidence{guard: guard}, UserHome: realUserHome()}
}

// newOpenCodeAdapter builds the installed OpenCode adapter for binary, a
// PROVIDER/MODEL name (empty for detection only, which needs no model) and the
// real user home.
func newOpenCodeAdapter(binary, model string, guard gitGuardFactory) opencode.Adapter {
	return opencode.Adapter{Binary: binary, Model: model, Workspaces: gitEvidence{guard: guard}, UserHome: realUserHome()}
}

// opencodeModelOption is the --opencode-model flag of `run` (ADR-0057 D2: one
// model per run, no graph schema change).
var opencodeModelOption = adapterOption{
	flag:        "opencode-model",
	placeholder: "PROVIDER/MODEL",
	validate:    opencode.ValidateModel,
	build: func(binary, model string, guard gitGuardFactory) agent.AgentAdapter {
		return newOpenCodeAdapter(binary, model, guard)
	},
}
