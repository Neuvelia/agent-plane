package main

import (
	"context"
	"os"
	"strings"

	"agentplane/internal/agent"
	"agentplane/internal/agent/codex"
	"agentplane/internal/capability"
	"agentplane/internal/gitstate"
	"agentplane/internal/proctree"
)

const (
	codexAdapterID    agent.AdapterID = "codex"
	claudeAdapterID   agent.AdapterID = "claude"
	cursorAdapterID   agent.AdapterID = "cursor-agent"
	geminiAdapterID   agent.AdapterID = "gemini"
	grokAdapterID     agent.AdapterID = "grok"
	copilotAdapterID  agent.AdapterID = "copilot"
	opencodeAdapterID agent.AdapterID = "opencode"
)

// gitGuardFactory builds the shared Git control-file guard for a workspace
// root (ADR-0051 §4). Rows receive it so tests can check the wiring.
type gitGuardFactory func(ctx context.Context, root string) (agent.GitGuard, error)

// sharedGitGuard is the production guard: gitstate's, over the root's own
// control locations.
func sharedGitGuard(ctx context.Context, root string) (agent.GitGuard, error) {
	guard, err := gitstate.NewGuard(ctx, root, gitstate.GitControlPaths)
	if err != nil {
		return nil, err
	}
	return guard, nil
}

// realUserHome is the real user's home directory that CLI adapters with a
// private HOME receive, so their workspace-configuration walk can skip the
// CLI's user-level entries there (owner decision A, ADR-0053, ADR-0054,
// ADR-0055, ADR-0056). It is resolved here, in the composition root (R4); an
// unknown home is empty, which skips nothing and so fails closed.
func realUserHome() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

// adapterRow is the whole composition-root footprint of one installed Agent
// adapter. A new adapter is one row here plus its own package: the `run` and
// `serve` flags (--adapter, --<id>-bin), validation, the remedy texts and the
// capability row all derive from the table.
type adapterRow struct {
	id agent.AdapterID
	// display names the CLI in remedies and flag help: "the installed <display> CLI".
	display string
	// build constructs the adapter for an absolute binary path. A row with an
	// empty unguarded must hand guard to the adapter, which runs it around its
	// child before the process starts and after it ends;
	// TestGuardedAdapterRowsRunTheSharedGitGuard checks every such row.
	build func(binary string, guard gitGuardFactory) agent.AgentAdapter
	// unguarded states why the adapter does not use the shared Git guard.
	// Empty means it must (ADR-0051 §4: every adapter whose agent has
	// file-write tools).
	unguarded string
	// option is an extra flag `run` and `serve` require next to the binary (the
	// OpenCode model, ADR-0057 D2, ADR-0060 decision 1); nil for most adapters.
	// Detection needs no option, so a binary without it only feeds detection.
	option *adapterOption
	// providerEnv names the authentication variables the adapter's ADR
	// documents (ADR-0062 decision 2). Names only: no value is ever read.
	providerEnv []string
}

// adapterOption is one extra required `run` flag of an adapter row.
type adapterOption struct {
	// flag is the flag name without the dashes; placeholder names its value in
	// usage and remedies.
	flag, placeholder string
	// validate rejects a malformed value before any run starts.
	validate func(value string) error
	// build constructs the adapter for an absolute binary path, the value and
	// the Git guard, under the same guard contract as adapterRow.build.
	build func(binary, value string, guard gitGuardFactory) agent.AgentAdapter
}

// optionUsage is " --<flag> <PLACEHOLDER>" for a row with an option, else "".
func (r adapterRow) optionUsage() string {
	if r.option == nil {
		return ""
	}
	return " --" + r.option.flag + " " + r.option.placeholder
}

// adapterTable lists the adapters `run` and `serve` can register.
// It is built per command, never stored globally (R8); tests build their own.
type adapterTable []adapterRow

// installedAdapters is the production table: every configuration walk goes
// to the filesystem root.
func installedAdapters() adapterTable {
	return adaptersWithin("")
}

// adaptersWithin is the production table with each CLI adapter's
// workspace-configuration walk stopped at boundary (inclusive). Empty keeps
// the production walk; only tests pass a directory (configBoundaryKey).
func adaptersWithin(boundary string) adapterTable {
	return adaptersFor(boundary, proctree.Policy{})
}

// adaptersFor is adaptersWithin with every CLI adapter stopping its process
// tree by policy: the --cancel-grace and the second-interrupt channel of the
// command (F3.4 task 2).
func adaptersFor(boundary string, policy proctree.Policy) adapterTable {
	return append(codexAndClaudeRows(policy), otherCLIRows(boundary, policy)...)
}

// codexAndClaudeRows are the rows without a workspace-configuration walk.
func codexAndClaudeRows(policy proctree.Policy) adapterTable {
	return adapterTable{
		{
			id: codexAdapterID, display: "Codex",
			build: func(binary string, _ gitGuardFactory) agent.AgentAdapter {
				return codex.Adapter{Binary: binary, Termination: policy}
			},
			unguarded: "Codex runs inside its own workspace-write OS sandbox (ADR-0010), not under file-tool permissions; whether it also needs the guard is outside F1.2b",
		},
		{
			id: claudeAdapterID, display: "Claude Code", providerEnv: []string{"ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN"},
			build: func(binary string, guard gitGuardFactory) agent.AgentAdapter {
				adapter := newClaudeAdapter(binary, guard)
				adapter.Termination = policy
				return adapter
			},
		},
	}
}

// otherCLIRows are the rows whose configuration walk stops at boundary.
func otherCLIRows(boundary string, policy proctree.Policy) adapterTable {
	return adapterTable{
		{
			id: cursorAdapterID, display: "Cursor CLI", providerEnv: []string{"CURSOR_API_KEY"},
			build: func(binary string, guard gitGuardFactory) agent.AgentAdapter {
				adapter := newCursorAdapter(binary, boundary, guard)
				adapter.Termination = policy
				return adapter
			},
		},
		{
			id: geminiAdapterID, display: "Gemini CLI", providerEnv: []string{"GEMINI_API_KEY"},
			build: func(binary string, guard gitGuardFactory) agent.AgentAdapter {
				adapter := newGeminiAdapter(binary, boundary, guard)
				adapter.Termination = policy
				return adapter
			},
		},
		{
			id: grokAdapterID, display: "Grok Build", providerEnv: []string{"XAI_API_KEY"},
			build: func(binary string, guard gitGuardFactory) agent.AgentAdapter {
				adapter := newGrokAdapter(binary, boundary, guard)
				adapter.Termination = policy
				return adapter
			},
		},
		{
			id: copilotAdapterID, display: "GitHub Copilot", providerEnv: []string{"COPILOT_GITHUB_TOKEN", "GH_TOKEN"},
			build: func(binary string, guard gitGuardFactory) agent.AgentAdapter {
				adapter := newCopilotAdapter(binary, boundary, guard)
				adapter.Termination = policy
				return adapter
			},
		},
		{
			id: opencodeAdapterID, display: "OpenCode",
			build: func(binary string, guard gitGuardFactory) agent.AgentAdapter {
				adapter := newOpenCodeAdapter(binary, "", boundary, guard)
				adapter.Termination = policy
				return adapter
			},
			option: opencodeModelOption(boundary, policy),
		},
	}
}

// adapter builds the row's adapter with the production Git guard.
func (r adapterRow) adapter(binary string) agent.AgentAdapter {
	return r.build(binary, sharedGitGuard)
}

// runAdapter builds the adapter `run` registers: with the production Git
// guard and, for a row with an option, the option's value.
func (r adapterRow) runAdapter(binary, option string) agent.AgentAdapter {
	if r.option == nil {
		return r.adapter(binary)
	}
	return r.option.build(binary, option, sharedGitGuard)
}

// binFlag is the name of the row's binary flag, without the dashes.
func (r adapterRow) binFlag() string { return string(r.id) + "-bin" }

func (t adapterTable) row(id agent.AdapterID) (adapterRow, bool) {
	for _, row := range t {
		if row.id == id {
			return row, true
		}
	}
	return adapterRow{}, false
}

// ids names the table's adapters as "a, b" for help text.
func (t adapterTable) ids() string {
	return strings.Join(t.idList(), ", ")
}

// choices names the table's adapters as "a or b" for usage errors.
func (t adapterTable) choices() string {
	ids := t.idList()
	if len(ids) < 2 {
		return strings.Join(ids, "")
	}
	return strings.Join(ids[:len(ids)-1], ", ") + " or " + ids[len(ids)-1]
}

func (t adapterTable) idList() []string {
	ids := make([]string, len(t))
	for i, row := range t {
		ids[i] = string(row.id)
	}
	return ids
}

// cliRemedy is the remedy `run` gives for an adapter it did not register: the
// flags that register it. Only adapters in the table have a message.
func (t adapterTable) cliRemedy(id agent.AdapterID) string {
	row, ok := t.row(id)
	if !ok {
		return ""
	}
	return "run with --adapter " + string(id) + " --" + row.binFlag() + " ABSOLUTE_PATH" + row.optionUsage() + " of the installed " + row.display + " CLI"
}

// registeredRemedy is the remedy `run` gives for an adapter --adapter
// registered: repeating the flags the user already passed would not help, so
// it points at the binary they named instead.
func (t adapterTable) registeredRemedy(id agent.AdapterID) string {
	row, ok := t.row(id)
	if !ok {
		return ""
	}
	return "check that the " + row.display + " CLI named by --" + row.binFlag() + " is installed and runs"
}

// serveRemedy is the remedy `serve` (the desktop engine) gives for an adapter
// it was started without (ADR-0060 decision 5).
func (t adapterTable) serveRemedy(id agent.AdapterID) string {
	row, ok := t.row(id)
	if !ok {
		return "the desktop engine has no such Agent adapter"
	}
	return "the engine was started without --" + row.binFlag() + "; in the desktop, choose the " + row.display + " CLI in Settings, Agents"
}

// adapterBins maps an adapter ID to the absolute binary path its flag named.
type adapterBins map[agent.AdapterID]string

// capabilityAgents lists the table's adapters for capability detection: one
// with its adapter when a binary was given, and, for an adapter whose CLI the
// generic agent CLI list does not cover, a row that only looks it up on PATH.
func (t adapterTable) capabilityAgents(bins adapterBins) []capability.Agent {
	var agents []capability.Agent
	for _, row := range t {
		switch {
		case bins[row.id] != "":
			agents = append(agents, capability.Agent{ID: string(row.id), Command: string(row.id), Adapter: row.adapter(bins[row.id])})
		case !listedAgentCLI(row.id):
			agents = append(agents, capability.Agent{ID: string(row.id), Command: string(row.id)})
		}
	}
	return agents
}

func listedAgentCLI(id agent.AdapterID) bool {
	for _, cli := range capability.AgentCLIs {
		if cli.ID == string(id) {
			return true
		}
	}
	return false
}
