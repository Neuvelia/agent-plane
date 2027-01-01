package runexport

import (
	"encoding/json"
	"regexp"
	"strconv"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

const (
	usagePort    = "usage"
	agentType    = "agent"
	maxModelName = 128
)

var (
	tokenText    = regexp.MustCompile(`^[0-9]+$`)
	costText     = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)
	currencyText = regexp.MustCompile(`^[A-Za-z]{3,8}$`)
)

// usageFromValue returns the usage a value_recorded event carries, or nil when
// the event is not a usage event or carries nothing usable.
func usageFromValue(p events.ValueRecordedPayload, nodeType string) *Usage {
	if !isUsageEvent(p, nodeType) {
		return nil
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal([]byte(*p.Value), &members); err != nil {
		return nil
	}
	u := &Usage{
		InputTokens:  tokenMember(members["input_tokens"]),
		OutputTokens: tokenMember(members["output_tokens"]),
		ProviderCost: costMember(members["provider_cost"]),
		Currency:     currencyMember(members["currency"]),
		ModelName:    modelMember(members["model_name"]),
	}
	boundNumbers(u)
	if *u == (Usage{}) {
		return nil
	}
	return u
}

// boundNumbers holds a recorded output to the bounds of usage_recorded, so the
// export never shows a number the event would refuse (ADR-0107 decision 7).
func boundNumbers(u *Usage) {
	p := events.UsageRecordedPayload{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens}
	if u.ProviderCost != nil {
		p.ProviderCost = *u.ProviderCost
	}
	bounded := p.Bounded()
	u.InputTokens, u.OutputTokens = bounded.InputTokens, bounded.OutputTokens
	if bounded.ProviderCost == "" {
		u.ProviderCost = nil
	}
}

// usageFromEvent maps a usage_recorded payload, which the event schema has
// already validated.
func usageFromEvent(p events.UsageRecordedPayload) *Usage {
	u := &Usage{InputTokens: p.InputTokens, OutputTokens: p.OutputTokens}
	if p.ProviderCost != "" {
		u.ProviderCost = &p.ProviderCost
	}
	if p.Currency != "" {
		u.Currency = &p.Currency
	}
	return u
}

// preferReported is the usage of one attempt (ADR-0107 decision 7). The numbers
// and the currency come from the usage_recorded event alone when there is one,
// so a recorded usage output is never counted again; the model name, which the
// event does not carry, still comes from that output.
func preferReported(recorded, reported *Usage) *Usage {
	if reported == nil {
		return recorded
	}
	out := *reported
	if recorded != nil {
		out.ModelName = recorded.ModelName
	}
	return &out
}

// isUsageEvent applies the selection rules of F3.7 requirement 3: the output
// port of an Agent node, not a selected input, not truncated or omitted.
func isUsageEvent(p events.ValueRecordedPayload, nodeType string) bool {
	return p.Type == "json" && p.Port == usagePort && p.Select == "" && nodeType == agentType &&
		p.Value != nil && !p.Truncated
}

func tokenMember(raw json.RawMessage) *int64 {
	if !tokenText.Match(raw) {
		return nil
	}
	n, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil {
		return nil
	}
	return &n
}

func costMember(raw json.RawMessage) *string {
	text := string(raw)
	var s string
	if len(raw) > 0 && raw[0] == '"' {
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil
		}
		text = s
	}
	if !costText.MatchString(text) {
		return nil
	}
	return &text
}

func currencyMember(raw json.RawMessage) *string {
	s, ok := stringMember(raw)
	if !ok || !currencyText.MatchString(s) {
		return nil
	}
	return &s
}

func modelMember(raw json.RawMessage) *string {
	s, ok := stringMember(raw)
	if !ok || s == "" || len(s) > maxModelName {
		return nil
	}
	return &s
}

func stringMember(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || raw[0] != '"' {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}
