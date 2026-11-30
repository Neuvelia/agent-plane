package main

import (
	"fmt"
	"sort"
	"strings"

	"agentplane/internal/agent"
	"agentplane/internal/domain/graph"
)

// requireRedactedAgentEnvironment fails when an Agent node's environment_refs
// delivers a variable that --redact-env does not name (ADR-0058). An adapter
// passes those values to a process whose output reaches events and results,
// and only --redact-env values are masked there. A name that is not set in
// lookup delivers nothing and needs no redaction. The error names variables,
// never their values.
func requireRedactedAgentEnvironment(def *graph.Definition, redacted inputFlags, lookup func(string) (string, bool)) error {
	covered := make(map[string]bool, len(redacted))
	for _, name := range redacted {
		covered[name] = true
	}
	missing := map[string]bool{}
	for _, id := range sortedNodeIDs(def) {
		refs, err := agent.EnvironmentRefs(def.Nodes[id])
		if err != nil {
			return fmt.Errorf("node %q: %w", id, err)
		}
		for _, name := range refs {
			if _, set := lookup(name); set && !covered[name] {
				missing[name] = true
			}
		}
	}
	if len(missing) == 0 {
		return nil
	}
	names := make([]string, 0, len(missing))
	for name := range missing {
		names = append(names, name)
	}
	sort.Strings(names)
	return fmt.Errorf("agent environment_refs deliver %s without redaction; pass --redact-env for each name (ADR-0058)", strings.Join(names, ", "))
}
