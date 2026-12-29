package main

import (
	"reflect"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/shell"
	"github.com/Neuvelia/tarmind/internal/store"
)

// shellNodeType is the node type the composed executor hands secrets to.
const shellNodeType = "shell"

// selectExecutor chooses the executor for a graph without an Agent adapter:
// the bare Shell executor for plain Shell graphs, so their output rules stay
// exactly as they were, and the composed node executor for everything else.
// run and serve share it so both entry points deliver secrets alike. Every
// process tree an executor owns is stopped by policy.
func selectExecutor(def *graph.Definition, remedy func(agent.AdapterID) string, policy proctree.Policy, record processRecorders) runtime.Executor {
	return selectAgentExecutor(def, agent.Executor{Remedy: remedy}, policy, record)
}

// selectAgentExecutor is selectExecutor with the Agent executor given whole,
// so `serve` can hand it the adapters it registered at start.
func selectAgentExecutor(def *graph.Definition, agents agent.Executor, policy proctree.Policy, record processRecorders) runtime.Executor {
	if needsNodeExecutor(def) {
		return nodeExecutor{agents: agents, policy: policy, record: record}
	}
	return shell.Executor{Policy: policy, Recorder: record.nodes(store.ProcessShell)}
}

// needsNodeExecutor reports whether the graph needs the composed executor: a
// node that is not Shell, a loop, a node that is assigned secrets, or a
// declared execution policy. Only the composed executor hands runtime-owned
// values (a granted secret_env, the launcher rules of F3.9a T6a) to Shell.
func needsNodeExecutor(def *graph.Definition) bool {
	if graph.DeclaresExecutionPolicy(def) {
		return true
	}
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
