package runtime

import (
	"context"
	"errors"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// DecisionProvider blocks until a human decides or ctx ends. The scheduler
// calls it once per human node run, so a provider that serves several
// channels (CLI, API) owns first-decision-wins and idempotency (ADR-0017).
type DecisionProvider interface {
	Decide(context.Context, run.ApprovalRequest) (run.Decision, error)
}

type rejectedError struct{}

func (rejectedError) Error() string          { return "human approval rejected" }
func (rejectedError) DiagnosticCode() string { return "human_rejected" }

type decisionError struct{ msg string }

func (e decisionError) Error() string        { return e.msg }
func (decisionError) DiagnosticCode() string { return "human_decision_invalid" }

func hasHumanNode(d *graph.Definition) (string, bool) {
	for _, id := range sortedDefinitionIDs(d) {
		if d.Nodes[id].Type == "human" {
			return id, true
		}
	}
	return "", false
}

// firstHumanNode is what a new run needs a provider for: its first human node,
// none when the graph has none.
func firstHumanNode(d *graph.Definition) []string {
	if id, ok := hasHumanNode(d); ok {
		return []string{id}
	}
	return nil
}

// preflightHuman refuses a run without a provider for the human nodes in asks.
func preflightHuman(d *graph.Definition, p DecisionProvider, asks []string) error {
	if len(asks) == 0 || p != nil {
		return nil
	}
	diagnostics := make([]graph.Diagnostic, 0, len(asks))
	for _, id := range asks {
		diagnostics = append(diagnostics, graph.Diagnostic{
			Severity: graph.SeverityError, Code: "E_HUMAN_NO_PROVIDER", GraphID: d.ID,
			Location:   graph.DiagnosticLocation{NodeID: id, Path: "nodes." + id},
			Message:    "graph contains a human node but no decision provider is configured",
			Suggestion: "run with --approve/--reject NODE, an interactive terminal, or the local API",
		})
	}
	return &run.PreflightError{Diagnostics: graph.ValidationResult{Diagnostics: diagnostics}}
}

func redactText(r *logRedactor, s string) string {
	c := r.clone()
	b := append([]byte{}, c.Write(events.Stdout, []byte(strings.ToValidUTF8(s, "")))...)
	b = append(b, c.Flush(events.Stdout)...)
	return string(b)
}

func truncateUTF8(s string, limit int) (string, bool) {
	if len(s) <= limit {
		return s, false
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit], true
}

// approvalOf is what node id asks. A node that already waited when the run was
// interrupted asks nothing again: it is decided on the recorded request
// (F3.3 T5). Any other node builds its request and appends approval_requested.
func (m *runMachine) approvalOf(id string, n graph.NodeDefinition, in map[string]graph.Value, r *logRedactor) run.ApprovalRequest {
	request := run.ApprovalRequest{RunID: m.result.RunID, NodeID: id, NodeRunID: m.nodes[id].NodeRunID}
	payload, recorded := m.asked[id]
	if recorded {
		payload = maskedRequest(payload, r)
	} else {
		payload = m.newApproval(id, n, in, r)
		m.appendEvent(events.Event{Type: events.ApprovalRequested, NodeID: id, NodeRunID: request.NodeRunID, Payload: payload})
	}
	request.Prompt, request.Context, request.BlastRadius = payload.Prompt, slices.Clone(payload.Context), payload.BlastRadius.Clone()
	return request
}

// maskedRequest is a recorded request with what this process redacts masked: a
// value may have become a secret since the request was recorded. The event
// stays as it is.
func maskedRequest(p events.ApprovalRequestedPayload, r *logRedactor) events.ApprovalRequestedPayload {
	p.Prompt = redactText(r, p.Prompt)
	p.Context = slices.Clone(p.Context)
	for i := range p.Context {
		p.Context[i].Value = redactText(r, p.Context[i].Value)
	}
	return p
}

// newApproval builds the redacted, bounded request of node id.
func (m *runMachine) newApproval(id string, n graph.NodeDefinition, in map[string]graph.Value, r *logRedactor) events.ApprovalRequestedPayload {
	prompt, _ := n.Config["prompt"].(string)
	prompt, _ = truncateUTF8(redactText(r, prompt), events.MaxApprovalPrompt)
	names, _ := stringItems(n.Config["context_inputs"])
	contextItems := make([]events.ApprovalContext, 0, len(names))
	for _, name := range names {
		value, ok := in[name].AsString()
		if !ok {
			continue
		}
		text, cut := truncateUTF8(redactText(r, value), events.MaxApprovalContextValue)
		contextItems = append(contextItems, events.ApprovalContext{Name: name, Value: text, Truncated: cut})
	}
	// The level is advisory (F3.9d FR7): it is recorded and shown, never used to
	// decide, skip or approve.
	return events.ApprovalRequestedPayload{Prompt: prompt, Context: contextItems, BlastRadius: m.blastRadius(id)}
}

// recordDecision appends the answer to request. A decision a provider already
// accepted is a fact the person acted on, so it is recorded even if
// cancellation arrived at the same moment; the node is then cancelled rather
// than succeeded or failed.
func (m *runMachine) recordDecision(request run.ApprovalRequest, decision run.Decision, r *logRedactor) {
	comment, _ := truncateUTF8(redactText(r, decision.Comment), events.MaxApprovalComment)
	verdict := events.ApprovalRejected
	if decision.Approve {
		verdict = events.ApprovalApproved
	}
	m.appendEvent(events.Event{Type: events.ApprovalDecided, NodeID: request.NodeID, NodeRunID: request.NodeRunID, Payload: events.ApprovalDecidedPayload{Decision: verdict, Comment: comment}})
}

// humanNode runs on a worker like any node. The node stays "running" for the
// scheduler; waiting is the interval between approval_requested and
// approval_decided. The batch barrier is unchanged, so nodes that share its
// batch keep running, and their results are recorded, while this one waits.
func (m *runMachine) humanNode(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, r *logRedactor) completedNode {
	done := func(out map[string]graph.Value, err error) completedNode {
		return completedNode{id: id, outputs: out, err: err}
	}
	if err := ctx.Err(); err != nil {
		return done(nil, err)
	}
	if m.decisions == nil {
		return done(nil, decisionError{"no decision provider"})
	}
	request := m.approvalOf(id, n, in, r)
	decision, err := m.decisions.Decide(ctx, request)
	if err != nil {
		if ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
			return done(nil, err)
		}
		return done(nil, decisionError{"decision provider failed"})
	}
	m.recordDecision(request, decision, r)
	if err := ctx.Err(); err != nil {
		return done(nil, err)
	}
	if !decision.Approve {
		if mode, _ := n.Config["on_reject"].(string); mode == graph.HumanRejectContinue {
			// The graph configured an explicit path (ADR-0043): the node succeeds and
			// publishes the verdict. Validation lets only graph outputs receive it.
			return done(map[string]graph.Value{"decision": graph.NewStringValue(events.ApprovalRejected)}, nil)
		}
		return done(nil, rejectedError{})
	}
	return done(map[string]graph.Value{"decision": graph.NewStringValue(events.ApprovalApproved)}, nil)
}

func stringItems(value any) ([]string, bool) {
	switch items := value.(type) {
	case []string:
		return items, true
	case []any:
		out := make([]string, 0, len(items))
		for _, item := range items {
			s, ok := item.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	}
	return nil, false
}
