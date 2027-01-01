// Package usage adds up what the Agent calls of one run reported they used
// (F3.10a, ADR-0107). It reads the usage_recorded events and nothing else: an
// unknown value stays unknown, never 0.
package usage

import (
	"slices"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// Node says how the graph declares one Agent node.
type Node struct {
	// Loop reports that the node's calls are its attempts; without a loop each
	// node run is one call.
	Loop bool
}

// Call is one Agent call: an attempt of a loop, or a node run without a loop.
type Call struct {
	NodeRunID events.NodeRunID
	// AttemptID and Number are empty outside a loop.
	AttemptID events.AttemptID
	Number    int
	// Earlier marks a call of a node run that a resume replaced.
	Earlier bool
	// Usage is what the call recorded; an absent member is unknown.
	Usage events.UsageRecordedPayload
	// adapter is the tier's adapter; empty without tiers.
	adapter string
}

// NodeUsage is the calls of one Agent node and their totals.
type NodeUsage struct {
	NodeID       string
	Calls        []Call
	InputTokens  Tokens
	OutputTokens Tokens
	Cost         Cost
}

// Report is the usage of one run. A run has no cost total: costs of different
// nodes are not added.
type Report struct {
	// GraphUnknown reports that the run's graph is not known, so there may be
	// Agent calls that Nodes does not list.
	GraphUnknown bool
	// Nodes are the Agent nodes that made a call, in the order of their first.
	Nodes        []NodeUsage
	InputTokens  Tokens
	OutputTokens Tokens
}

// Build reduces the events of one run. agents names the Agent nodes of the
// run's graph; nil says the graph is not known, and then only the calls that
// recorded usage are listed and every total is incomplete. The result is nil
// only for a graph that is known to have no Agent node.
func Build(evs []events.Event, agents map[string]Node) *Report {
	r := &reducer{agents: agents, nodes: map[string]*nodeCalls{}}
	for _, e := range evs {
		r.add(e)
	}
	return r.report()
}

type reducer struct {
	agents map[string]Node
	nodes  map[string]*nodeCalls
	order  []*nodeCalls
}

type nodeCalls struct {
	id    string
	calls []Call
	// lastRun is the node's newest node run.
	lastRun events.NodeRunID
}

func (r *reducer) add(e events.Event) {
	declared, agent := r.agents[e.NodeID]
	// Without the graph any node may be an Agent: its attempts and node runs
	// are read too, and report keeps the calls that recorded usage.
	if r.agents != nil && !agent {
		return
	}
	switch p := e.Payload.(type) {
	case events.NodeStartedPayload:
		r.node(e.NodeID).lastRun = e.NodeRunID
		if agent && !declared.Loop {
			r.call(e)
		}
	case events.AttemptStartedPayload:
		c := r.call(e)
		c.Number, c.adapter = p.Number, p.Adapter
	case events.UsageRecordedPayload:
		r.call(e).Usage = p
	}
}

func (r *reducer) node(id string) *nodeCalls {
	n, ok := r.nodes[id]
	if !ok {
		n = &nodeCalls{id: id}
		r.nodes[id] = n
		r.order = append(r.order, n)
	}
	return n
}

// call returns the call the event belongs to, adding it when it is new.
func (r *reducer) call(e events.Event) *Call {
	n := r.node(e.NodeID)
	n.lastRun = e.NodeRunID
	for i := range n.calls {
		if n.calls[i].NodeRunID == e.NodeRunID && n.calls[i].AttemptID == e.AttemptID {
			return &n.calls[i]
		}
	}
	n.calls = append(n.calls, Call{NodeRunID: e.NodeRunID, AttemptID: e.AttemptID})
	return &n.calls[len(n.calls)-1]
}

func (r *reducer) report() *Report {
	if r.agents != nil && len(r.agents) == 0 {
		return nil
	}
	report := &Report{GraphUnknown: r.agents == nil}
	var all []Call
	for _, n := range r.order {
		if report.GraphUnknown {
			n.calls = slices.DeleteFunc(n.calls, func(c Call) bool { return !c.Usage.Known() })
		}
		if len(n.calls) == 0 {
			continue
		}
		for i := range n.calls {
			n.calls[i].Earlier = n.calls[i].NodeRunID != n.lastRun
		}
		report.Nodes = append(report.Nodes, NodeUsage{
			NodeID: n.id, Calls: n.calls,
			InputTokens:  sumTokens(n.calls, inputOf, report.GraphUnknown),
			OutputTokens: sumTokens(n.calls, outputOf, report.GraphUnknown),
			Cost:         sumCost(n.calls, report.GraphUnknown),
		})
		all = append(all, n.calls...)
	}
	report.InputTokens = sumTokens(all, inputOf, report.GraphUnknown)
	report.OutputTokens = sumTokens(all, outputOf, report.GraphUnknown)
	return report
}
