package main

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/app/usage"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
)

// The node type that makes Agent calls, and the word for a value that nobody
// reported.
const (
	agentNodeType = "agent"
	unknownUsage  = "unknown"
)

// cliUsage is the `usage` object of `runs show --json` (F3.10a). An absent
// number is unknown, never 0. A run has no cost: costs of different nodes are
// not added.
type cliUsage struct {
	// GraphUnreadable reports that the run's graph cannot be read, so Nodes may
	// not list every Agent call.
	GraphUnreadable bool `json:"graph_unreadable,omitempty"`

	InputTokens  cliTokens      `json:"input_tokens"`
	OutputTokens cliTokens      `json:"output_tokens"`
	Nodes        []cliNodeUsage `json:"nodes"`
}

type cliTokens struct {
	Total      *int64 `json:"total,omitempty"`
	Incomplete bool   `json:"incomplete"`
}

type cliCost struct {
	Total      string `json:"total,omitempty"`
	Currency   string `json:"currency,omitempty"`
	NotAdded   bool   `json:"not_added,omitempty"`
	Incomplete bool   `json:"incomplete"`
}

type cliNodeUsage struct {
	NodeID       string         `json:"node_id"`
	InputTokens  cliTokens      `json:"input_tokens"`
	OutputTokens cliTokens      `json:"output_tokens"`
	Cost         cliCost        `json:"cost"`
	Calls        []cliCallUsage `json:"calls"`
}

type cliCallUsage struct {
	NodeRunID    events.NodeRunID `json:"node_run_id"`
	AttemptID    events.AttemptID `json:"attempt_id,omitempty"`
	Attempt      int              `json:"attempt,omitempty"`
	BeforeResume bool             `json:"before_resume,omitempty"`
	InputTokens  *int64           `json:"input_tokens,omitempty"`
	OutputTokens *int64           `json:"output_tokens,omitempty"`
	ProviderCost string           `json:"provider_cost,omitempty"`
	Currency     string           `json:"currency,omitempty"`
}

// storedUsage reduces the usage of a stored run; nil for a graph without an
// Agent node. The graph snapshot says which nodes are Agents; one that does not
// parse leaves only the calls that recorded usage, and incomplete totals.
func storedUsage(record store.Record) *usage.Report {
	def, err := yamlgraph.Parse(record.Graph)
	if err != nil {
		return usage.Build(record.Events, nil)
	}
	agents := map[string]usage.Node{}
	for id, node := range def.Nodes {
		if node.Type == agentNodeType {
			agents[id] = usage.Node{Loop: node.Loop != nil}
		}
	}
	return usage.Build(record.Events, agents)
}

func usageDocument(report *usage.Report) *cliUsage {
	if report == nil {
		return nil
	}
	doc := &cliUsage{GraphUnreadable: report.GraphUnknown, InputTokens: tokensDocument(report.InputTokens), OutputTokens: tokensDocument(report.OutputTokens), Nodes: []cliNodeUsage{}}
	for _, n := range report.Nodes {
		node := cliNodeUsage{NodeID: n.NodeID, InputTokens: tokensDocument(n.InputTokens), OutputTokens: tokensDocument(n.OutputTokens), Cost: cliCost(n.Cost)}
		for _, c := range n.Calls {
			node.Calls = append(node.Calls, cliCallUsage{
				NodeRunID: c.NodeRunID, AttemptID: c.AttemptID, Attempt: c.Number, BeforeResume: c.Earlier,
				InputTokens: c.Usage.InputTokens, OutputTokens: c.Usage.OutputTokens,
				ProviderCost: c.Usage.ProviderCost, Currency: c.Usage.Currency,
			})
		}
		doc.Nodes = append(doc.Nodes, node)
	}
	return doc
}

func tokensDocument(t usage.Tokens) cliTokens {
	out := cliTokens{Incomplete: t.Incomplete}
	if t.Known {
		out.Total = &t.Total
	}
	return out
}

// renderUsage prints the usage of each call, node and the run; nothing for a
// graph without an Agent node.
func renderUsage(w io.Writer, report *usage.Report) error {
	if report == nil {
		return nil
	}
	if report.GraphUnknown && len(report.Nodes) == 0 {
		_, err := fmt.Fprintln(w, "usage unknown: the graph of this run cannot be read, so whether it had Agent calls is not known")
		return err
	}
	if !anyReported(report) {
		_, err := fmt.Fprintln(w, "usage unknown: no Agent call of this run reported any")
		return err
	}
	lines := []string{
		`usage as each provider's tool reported it, not a bill; "incomplete" means a call with unknown usage is left out`,
		fmt.Sprintf("  run: input %s, output %s", totalText(report.InputTokens), totalText(report.OutputTokens)),
	}
	for _, n := range report.Nodes {
		lines = append(lines, fmt.Sprintf("  %s: input %s, output %s, cost %s", terminalSafe(n.NodeID), totalText(n.InputTokens), totalText(n.OutputTokens), costText(n.Cost)))
		for _, c := range n.Calls {
			lines = append(lines, callLine(c))
		}
	}
	_, err := fmt.Fprintln(w, strings.Join(lines, "\n"))
	return err
}

// anyReported tells whether one call at least recorded a number. Without one,
// a line per call would only repeat unknown.
func anyReported(report *usage.Report) bool {
	return slices.ContainsFunc(report.Nodes, func(n usage.NodeUsage) bool {
		return slices.ContainsFunc(n.Calls, func(c usage.Call) bool { return c.Usage.Known() })
	})
}

func callLine(c usage.Call) string {
	label := "call"
	if c.Number > 0 {
		label = fmt.Sprintf("attempt %d", c.Number)
	}
	if c.Earlier {
		label += " (before a resume)"
	}
	cost := unknownUsage
	if c.Usage.ProviderCost != "" {
		cost = amountText(c.Usage.ProviderCost, c.Usage.Currency)
	}
	return fmt.Sprintf("    %s: input %s, output %s, cost %s", label, countText(c.Usage.InputTokens), countText(c.Usage.OutputTokens), cost)
}

func countText(n *int64) string {
	if n == nil {
		return unknownUsage
	}
	return fmt.Sprint(*n)
}

func totalText(t usage.Tokens) string {
	if !t.Known {
		return unknownUsage
	}
	return fmt.Sprint(t.Total) + incompleteText(t.Incomplete)
}

func costText(c usage.Cost) string {
	switch {
	case c.NotAdded:
		return "not added (see each call)" + incompleteText(c.Incomplete)
	case c.Total == "":
		return unknownUsage
	}
	return amountText(c.Total, c.Currency) + incompleteText(c.Incomplete)
}

func amountText(amount, currency string) string {
	if currency == "" {
		return amount + " (currency not reported)"
	}
	return amount + " " + currency
}

func incompleteText(incomplete bool) string {
	if incomplete {
		return " (incomplete)"
	}
	return ""
}
