package main

import (
	"strings"

	"agentplane/internal/agent"
	"agentplane/internal/agent/codex"
	"agentplane/internal/capability"
)

const (
	codexAdapterID    agent.AdapterID = "codex"
	claudeAdapterID   agent.AdapterID = "claude"
	cursorAdapterID   agent.AdapterID = "cursor-agent"
	geminiAdapterID   agent.AdapterID = "gemini"
	opencodeAdapterID agent.AdapterID = "opencode"
)

// adapterRow is the whole composition-root footprint of one installed Agent
// adapter. A new adapter is one row here plus its own package: the `run` and
// `serve` flags (--adapter, --<id>-bin), validation, the remedy texts and the
// capability row all derive from the table.
type adapterRow struct {
	id agent.AdapterID
	// display names the CLI in remedies and flag help: "the installed <display> CLI".
	display string
	// build constructs the adapter for an absolute binary path.
	build func(binary string) agent.AgentAdapter
	// option is an extra flag `run` requires next to the binary (the OpenCode
	// model, ADR-0057 D2); nil for most adapters. `serve` never registers it:
	// detection needs no option, so serve builds the row with build.
	option *adapterOption
}

// adapterOption is one extra required `run` flag of an adapter row.
type adapterOption struct {
	// flag is the flag name without the dashes; placeholder names its value in
	// usage and remedies.
	flag, placeholder string
	// validate rejects a malformed value before any run starts.
	validate func(value string) error
	// build constructs the adapter for an absolute binary path and the value.
	build func(binary, value string) agent.AgentAdapter
}

// optionUsage is " --<flag> <PLACEHOLDER>" for a row with an option, else "".
func (r adapterRow) optionUsage() string {
	if r.option == nil {
		return ""
	}
	return " --" + r.option.flag + " " + r.option.placeholder
}

// adapterTable lists every adapter `run` can register. Tests replace it to
// register a fake adapter.
var adapterTable = []adapterRow{
	{id: codexAdapterID, display: "Codex", build: func(binary string) agent.AgentAdapter { return codex.Adapter{Binary: binary} }},
	{id: claudeAdapterID, display: "Claude Code", build: func(binary string) agent.AgentAdapter { return newClaudeAdapter(binary) }},
	{id: cursorAdapterID, display: "Cursor CLI", build: func(binary string) agent.AgentAdapter { return newCursorAdapter(binary) }},
	{id: geminiAdapterID, display: "Gemini CLI", build: func(binary string) agent.AgentAdapter { return newGeminiAdapter(binary) }},
	{id: opencodeAdapterID, display: "OpenCode", build: func(binary string) agent.AgentAdapter { return newOpenCodeAdapter(binary, "") }, option: &opencodeModelOption},
}

// binFlag is the name of the row's binary flag, without the dashes.
func (r adapterRow) binFlag() string { return string(r.id) + "-bin" }

func adapterRowFor(id agent.AdapterID) (adapterRow, bool) {
	for _, row := range adapterTable {
		if row.id == id {
			return row, true
		}
	}
	return adapterRow{}, false
}

// adapterIDs names the table's adapters as "a, b" for help text.
func adapterIDs() string {
	ids := make([]string, len(adapterTable))
	for i, row := range adapterTable {
		ids[i] = string(row.id)
	}
	return strings.Join(ids, ", ")
}

// adapterChoices names the table's adapters as "a or b" for usage errors.
func adapterChoices() string {
	ids := strings.Split(adapterIDs(), ", ")
	if len(ids) < 2 {
		return strings.Join(ids, "")
	}
	return strings.Join(ids[:len(ids)-1], ", ") + " or " + ids[len(ids)-1]
}

// cliAgentRemedy is the remedy `run` gives for an adapter it did not register:
// the flags that register it. Only adapters in the table have a message.
func cliAgentRemedy(id agent.AdapterID) string {
	row, ok := adapterRowFor(id)
	if !ok {
		return ""
	}
	return "run with --adapter " + string(id) + " --" + row.binFlag() + " ABSOLUTE_PATH" + row.optionUsage() + " of the installed " + row.display + " CLI"
}

// registeredAgentRemedy is the remedy `run` gives for an adapter --adapter
// registered: repeating the flags the user already passed would not help, so
// it points at the binary they named instead.
func registeredAgentRemedy(id agent.AdapterID) string {
	row, ok := adapterRowFor(id)
	if !ok {
		return ""
	}
	return "check that the " + row.display + " CLI named by --" + row.binFlag() + " is installed and runs"
}

// serveAgentRemedy is the remedy `serve` (the desktop engine) gives: it runs no
// Agent adapter, so an Agent node runs from the CLI.
func serveAgentRemedy(id agent.AdapterID) string {
	const prefix = "the desktop engine runs no Agent adapter"
	row, ok := adapterRowFor(id)
	if !ok {
		return prefix
	}
	return prefix + "; run this graph with `agentplane run --adapter " + string(id) + " --" + row.binFlag() + " ABSOLUTE_PATH" + row.optionUsage() + "`"
}

// adapterBins maps an adapter ID to the absolute binary path its flag named.
type adapterBins map[agent.AdapterID]string

// capabilityAgents lists the table's adapters for capability detection: one
// with its adapter when a binary was given, and, for an adapter whose CLI the
// generic agent CLI list does not cover, a row that only looks it up on PATH.
func capabilityAgents(bins adapterBins) []capability.Agent {
	var agents []capability.Agent
	for _, row := range adapterTable {
		switch {
		case bins[row.id] != "":
			agents = append(agents, capability.Agent{ID: string(row.id), Command: string(row.id), Adapter: row.build(bins[row.id])})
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
