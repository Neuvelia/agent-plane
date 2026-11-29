package main

import (
	"reflect"

	"agentplane/internal/agent"
	"agentplane/internal/domain/graph"
	"agentplane/internal/runtime"
	"agentplane/internal/shell"
)

// shellNodeType is the node type the composed executor hands secrets to.
const shellNodeType = "shell"

// selectExecutor chooses the executor for a graph without an Agent adapter:
// the bare Shell executor for plain Shell graphs, so their output rules stay
// exactly as they were, and the composed node executor for everything else.
// run and serve share it so both entry points deliver secrets alike.
func selectExecutor(def *graph.Definition, remedy func(agent.AdapterID) string) runtime.Executor {
	if needsNodeExecutor(def) {
		return nodeExecutor{agents: agent.Executor{Remedy: remedy}}
	}
	return shell.Executor{}
}

// cliAgentRemedy is the remedy `run` gives for an adapter it did not register:
// the flags that register it. Only adapters with such flags have a message.
func cliAgentRemedy(id agent.AdapterID) string {
	switch id {
	case codexAdapterID:
		return "run with --adapter codex --codex-bin ABSOLUTE_PATH of the installed Codex CLI"
	case claudeAdapterID:
		return "run with --adapter claude --claude-bin ABSOLUTE_PATH of the installed Claude Code CLI"
	}
	return ""
}

// registeredAgentRemedy is the remedy `run` gives for an adapter --adapter
// registered: repeating the flags the user already passed would not help, so
// it points at the binary they named instead.
func registeredAgentRemedy(id agent.AdapterID) string {
	switch id {
	case codexAdapterID:
		return "check that the Codex CLI named by --codex-bin is installed and runs"
	case claudeAdapterID:
		return "check that the Claude Code CLI named by --claude-bin is installed and runs"
	}
	return ""
}

// serveAgentRemedy is the remedy `serve` (the desktop engine) gives: it runs no
// Agent adapter, so an Agent node runs from the CLI.
func serveAgentRemedy(id agent.AdapterID) string {
	const prefix = "the desktop engine runs no Agent adapter"
	switch id {
	case codexAdapterID:
		return prefix + "; run this graph with `agentplane run --adapter codex --codex-bin ABSOLUTE_PATH`"
	case claudeAdapterID:
		return prefix + "; run this graph with `agentplane run --adapter claude --claude-bin ABSOLUTE_PATH`"
	}
	return prefix
}

// needsNodeExecutor reports whether the graph needs the composed executor: a
// node that is not Shell, a loop, or a node that is assigned secrets. Only the
// composed executor hands runtime-owned values (a granted secret_env) to Shell.
func needsNodeExecutor(def *graph.Definition) bool {
	for _, node := range def.Nodes {
		if node.Type != shellNodeType || node.Loop != nil || assignsSecrets(node) {
			return true
		}
	}
	return false
}

// assignsSecrets is true only for a non-empty secret_env: an empty mapping
// assigns nothing and must not change the executor.
func assignsSecrets(node graph.NodeDefinition) bool {
	value := node.Config["secret_env"]
	if value == nil {
		return false
	}
	if mapping := reflect.ValueOf(value); mapping.Kind() == reflect.Map {
		return mapping.Len() > 0
	}
	return true // malformed: let validation report it, with the composed executor
}
