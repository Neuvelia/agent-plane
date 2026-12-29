package main

import (
	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/claudecode"
	"github.com/Neuvelia/tarmind/internal/agent/copilot"
	"github.com/Neuvelia/tarmind/internal/agent/cursor"
	"github.com/Neuvelia/tarmind/internal/agent/gemini"
	"github.com/Neuvelia/tarmind/internal/agent/grok"
	"github.com/Neuvelia/tarmind/internal/agent/opencode"
	"github.com/Neuvelia/tarmind/internal/proctree"
)

// The constructors below build the installed CLI adapters of the adapter
// table. Each gets the shared gitEvidence port with guard as its Git
// control-file guard; a nil guard fails closed in gitEvidence.GitGuard. Each
// adapter that walks workspace configuration stops that walk at boundary
// (inclusive); an empty boundary keeps the production walk to the filesystem
// root, and only tests pass a directory (adaptersWithin, configBoundaryKey).

// newClaudeAdapter builds the installed Claude Code adapter for binary.
func newClaudeAdapter(binary string, guard gitGuardFactory) claudecode.Adapter {
	return claudecode.Adapter{Binary: binary, Workspaces: gitEvidence{guard: guard}}
}

// newCursorAdapter builds the installed Cursor CLI adapter for binary, with the
// real user home.
func newCursorAdapter(binary, boundary string, guard gitGuardFactory) cursor.Adapter {
	return cursor.Adapter{Binary: binary, Workspaces: gitEvidence{guard: guard}, UserHome: realUserHome()}.WithConfigBoundary(boundary)
}

// newGeminiAdapter builds the installed Gemini CLI adapter for binary, with the
// real user home.
func newGeminiAdapter(binary, boundary string, guard gitGuardFactory) gemini.Adapter {
	return gemini.Adapter{Binary: binary, Workspaces: gitEvidence{guard: guard}, UserHome: realUserHome()}.WithConfigBoundary(boundary)
}

// newGrokAdapter builds the installed Grok Build adapter for binary, with the
// real user home.
func newGrokAdapter(binary, boundary string, guard gitGuardFactory) grok.Adapter {
	return grok.Adapter{Binary: binary, Workspaces: gitEvidence{guard: guard}, UserHome: realUserHome()}.WithConfigBoundary(boundary)
}

// newCopilotAdapter builds the installed Copilot CLI adapter for binary, with
// the real user home.
func newCopilotAdapter(binary, boundary string, guard gitGuardFactory) copilot.Adapter {
	return copilot.Adapter{Binary: binary, Workspaces: gitEvidence{guard: guard}, UserHome: realUserHome()}.WithConfigBoundary(boundary)
}

// newOpenCodeAdapter builds the installed OpenCode adapter for binary, a
// PROVIDER/MODEL name (empty for detection only, which needs no model) and the
// real user home.
func newOpenCodeAdapter(binary, model, boundary string, guard gitGuardFactory) opencode.Adapter {
	return opencode.Adapter{Binary: binary, Model: model, Workspaces: gitEvidence{guard: guard}, UserHome: realUserHome()}.WithConfigBoundary(boundary)
}

// opencodeModelOption is the --opencode-model flag of `run` (ADR-0057 D2: one
// model per run, no graph schema change); its adapter's configuration walk
// stops at boundary as in adaptersWithin, and its process tree stops by policy.
func opencodeModelOption(boundary string, policy proctree.Policy) *adapterOption {
	return &adapterOption{
		flag:        "opencode-model",
		placeholder: "PROVIDER/MODEL",
		validate:    opencode.ValidateModel,
		build: func(binary, model string, guard gitGuardFactory) agent.AgentAdapter {
			adapter := newOpenCodeAdapter(binary, model, boundary, guard)
			adapter.Termination = policy
			return adapter
		},
	}
}
