package main

import (
	"context"
	"net/http"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/api"
	"github.com/Neuvelia/tarmind/internal/capability"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// Reason codes of the Agent start refusals (ADR-0060 decision 4). Check 4.2's
// code is workspaceNotRegisteredCode.
const (
	agentEnvironmentNotRedactedCode = "agent_environment_not_redacted"
	adapterNotRegisteredCode        = "adapter_not_registered"
	adapterUnavailableCode          = "adapter_unavailable"
)

// agentStartChecks is everything the ADR-0060 decision 4 checks read. It is
// fixed when `serve` starts, except roots, which reads the registered set once
// per start.
type agentStartChecks struct {
	// redacted is the --redact-env name set; lookup reads whether a name is
	// set in the environment (os.LookupEnv when nil).
	redacted inputFlags
	lookup   func(string) (string, bool)
	roots    registeredRoots
	adapters serveAdapters
}

// beginAgentStart runs the ADR-0060 decision 4 checks in order (4.1
// redaction, 4.2 workspace, 4.3 registration, 4.4 Detect) and then marks the
// start as begun. A graph without Agent nodes passes untouched. Nothing is
// cached: every start reads the environment and probes again.
func beginAgentStart(ctx context.Context, def *graph.Definition, checks agentStartChecks) error {
	if err := refuseUnredactedEnvironment(def, checks); err != nil {
		return err
	}
	if err := refuseUnregisteredWorkspaces(ctx, def, checks.roots); err != nil {
		return err
	}
	if err := refuseUnregisteredAdapters(def, checks.adapters); err != nil {
		return err
	}
	if err := refuseUnavailableAdapters(ctx, def, checks.adapters); err != nil {
		return err
	}
	return api.BeginRun(ctx) // the client left: create nothing
}

// refuseUnredactedEnvironment is ADR-0060 decision 4.1, the ADR-0058 rule: a
// set variable an Agent node's environment_refs names must be in the
// redaction set. The refusal lists the names, sorted, and never a value.
func refuseUnredactedEnvironment(def *graph.Definition, checks agentStartChecks) error {
	lookup := checks.lookup
	if lookup == nil {
		lookup = os.LookupEnv
	}
	names, err := unredactedAgentEnvironment(def, checks.redacted, lookup)
	if err != nil {
		return &api.StartError{Status: http.StatusUnprocessableEntity, Message: err.Error()}
	}
	if len(names) == 0 {
		return nil
	}
	return &api.StartError{Status: http.StatusUnprocessableEntity, Code: agentEnvironmentNotRedactedCode, Message: "agent environment_refs deliver " + strings.Join(shownNames(names), ", ") + " without redaction; add the name to the adapter's extra environment names in Settings, Agents, or start serve with --redact-env NAME, then restart the engine (ADR-0058)"}
}

// nodesByAdapter maps each adapter an Agent node names, in its config or in a
// loop tier (F1.6b), to the sorted ids of the nodes naming it.
func nodesByAdapter(def *graph.Definition) map[agent.AdapterID][]string {
	byAdapter := map[agent.AdapterID][]string{}
	for _, id := range agentNodeIDs(def) {
		for _, view := range def.Nodes[id].TierNodes() {
			name, _ := view.Config["adapter"].(string)
			adapter := agent.AdapterID(name)
			if !slices.Contains(byAdapter[adapter], id) {
				byAdapter[adapter] = append(byAdapter[adapter], id)
			}
		}
	}
	return byAdapter
}

// sortedAdapters lists the adapter ids of byAdapter in order.
func sortedAdapters(byAdapter map[agent.AdapterID][]string) []agent.AdapterID {
	ids := make([]agent.AdapterID, 0, len(byAdapter))
	for id := range byAdapter {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// distinctSorted sorts node ids and drops repeats: a node with tiers can name
// several refused adapters.
func distinctSorted(ids []string) []string {
	sort.Strings(ids)
	return slices.Compact(ids)
}

// refuseUnregisteredAdapters is ADR-0060 decision 4.3: every adapter an Agent
// node names must be registered. The refusal carries the serve remedy of
// decision 5 and the sorted ids of the nodes that name an unregistered
// adapter.
func refuseUnregisteredAdapters(def *graph.Definition, adapters serveAdapters) error {
	byAdapter := nodesByAdapter(def)
	var nodes, remedies []string
	for _, id := range sortedAdapters(byAdapter) {
		if _, ok := adapters.built[id]; ok {
			continue
		}
		nodes = append(nodes, byAdapter[id]...)
		remedies = append(remedies, "adapter "+graph.ShownName(string(id))+" is not registered: "+adapters.remedy(id))
	}
	if len(nodes) == 0 {
		return nil
	}
	return &api.StartError{Status: http.StatusUnprocessableEntity, Code: adapterNotRegisteredCode, Message: strings.Join(remedies, "; "), Nodes: distinctSorted(nodes)}
}

// refuseUnavailableAdapters is ADR-0060 decision 4.4: Detect of every named
// adapter must report available. The probes run concurrently under ctx (one
// per distinct adapter, each with the adapter's own bound), are never cached,
// and report the existing capability status and reason code with the
// adapter's remedy, never a path. A cancelled ctx returns its error.
func refuseUnavailableAdapters(ctx context.Context, def *graph.Definition, adapters serveAdapters) error {
	byAdapter := nodesByAdapter(def)
	ids := sortedAdapters(byAdapter)
	tools := make([]capability.Tool, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tools[i] = capability.CheckAgent(ctx, capability.Agent{ID: string(id), Adapter: adapters.built[id]})
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	var nodes, reasons []string
	for i, tool := range tools {
		if tool.Status == capability.StatusAvailable {
			continue
		}
		nodes = append(nodes, byAdapter[ids[i]]...)
		reasons = append(reasons, unavailableText(adapters, ids[i], tool))
	}
	if len(nodes) == 0 {
		return nil
	}
	return &api.StartError{Status: http.StatusUnprocessableEntity, Code: adapterUnavailableCode, Message: strings.Join(reasons, "; "), Nodes: distinctSorted(nodes)}
}

// unavailableText is "<display> is not available (status[, reason]): remedy".
func unavailableText(adapters serveAdapters, id agent.AdapterID, tool capability.Tool) string {
	detail := string(tool.Status)
	if tool.Reason != "" {
		detail += ", " + tool.Reason
	}
	return adapters.displayName(id) + " is not available (" + detail + "): " + adapters.remedy(id)
}
