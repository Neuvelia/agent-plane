package runtime

import (
	"strconv"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// usageObserver records the first usage report of one executor call of an Agent
// node, at once: a run that stops later keeps it (F3.10a, ADR-0105). The
// caller serializes the reports and drops those that arrive after the call.
func (m *runMachine) usageObserver(scope eventScope, nodeType string, redaction *logRedactor) func(events.UsageRecordedPayload) {
	reported := false
	return func(p events.UsageRecordedPayload) {
		if reported || nodeType != nodeTypeAgent {
			return
		}
		reported = true
		if p = redactedUsage(p.Bounded(), redaction); p.Known() {
			m.appendEvent(events.Event{Type: events.UsageRecorded, NodeID: scope.nodeID, NodeRunID: scope.nodeRunID, AttemptID: scope.attemptID, Payload: p})
		}
	}
}

// redactedUsage leaves out every member whose text holds a value the run
// redacts: a masked number is not a number, so it is unknown.
func redactedUsage(p events.UsageRecordedPayload, template *logRedactor) events.UsageRecordedPayload {
	clean := func(text string) bool {
		r := template.clone()
		masked := append([]byte{}, r.Write(events.Stdout, []byte(text))...)
		return string(append(masked, r.Flush(events.Stdout)...)) == text
	}
	if p.InputTokens != nil && !clean(strconv.FormatInt(*p.InputTokens, 10)) {
		p.InputTokens = nil
	}
	if p.OutputTokens != nil && !clean(strconv.FormatInt(*p.OutputTokens, 10)) {
		p.OutputTokens = nil
	}
	if !clean(p.ProviderCost) {
		p.ProviderCost = ""
	}
	if !clean(p.Currency) || p.ProviderCost == "" {
		p.Currency = ""
	}
	return p
}
