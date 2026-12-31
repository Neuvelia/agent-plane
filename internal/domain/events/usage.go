package events

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// SchemaUsageRecorded is the first event schema (29, ADR-0107, F3.10a) with
// usage_recorded. A reader of schema 28 or older rejects a newer log as an
// unsupported schema (ADR-0027 decision 3).
const SchemaUsageRecorded = 29

// UsageRecorded states what one Agent attempt used, whatever its outcome.
const UsageRecorded Type = "usage_recorded"

// Bounds beyond which a reported number is not believed.
const (
	MaxUsageTokens    = 1 << 40
	MaxUsageCost      = 1e9
	MaxUsageCostBytes = 32
)

var (
	usageCostText     = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)
	usageCostExponent = regexp.MustCompile(`^([0-9]+)(?:\.([0-9]+))?[eE]([+-]?[0-9]+)$`)
	usageCurrencyText = regexp.MustCompile(`^[A-Za-z]{3,8}$`)
)

// UsageRecordedPayload is the usage an adapter reported for one call: of the
// attempt the envelope names, or of the node run for a node outside a loop. An
// absent member is unknown, which is not 0. It holds numbers and a currency
// code only, never other text from the agent.
type UsageRecordedPayload struct {
	InputTokens  *int64 `json:"input_tokens,omitempty"`
	OutputTokens *int64 `json:"output_tokens,omitempty"`
	// ProviderCost is a plain non-negative decimal: as the adapter spelled it,
	// or the same value written out when the adapter used an exponent.
	ProviderCost string `json:"provider_cost,omitempty"`
	// Currency is the code of ProviderCost and never stands without it.
	Currency string `json:"currency,omitempty"`
}

func (UsageRecordedPayload) eventPayload() {}

// Bounded returns p without the members that are not believable, each judged on
// its own, and with a cost that has an exponent written as a plain decimal.
func (p UsageRecordedPayload) Bounded() UsageRecordedPayload {
	out := UsageRecordedPayload{InputTokens: boundedTokens(p.InputTokens), OutputTokens: boundedTokens(p.OutputTokens)}
	if cost := plainCost(p.ProviderCost); boundedCost(cost) {
		out.ProviderCost = cost
		if usageCurrencyText.MatchString(p.Currency) {
			out.Currency = p.Currency
		}
	}
	return out
}

// Known reports whether p says anything: a token count or a cost.
func (p UsageRecordedPayload) Known() bool {
	return p.InputTokens != nil || p.OutputTokens != nil || p.ProviderCost != ""
}

func boundedTokens(n *int64) *int64 {
	if n == nil || *n < 0 || *n > MaxUsageTokens {
		return nil
	}
	return copyCount(n)
}

func copyCount(n *int64) *int64 {
	if n == nil {
		return nil
	}
	count := *n
	return &count
}

// plainCost writes a cost with an exponent as a plain decimal of the same
// value, by moving the point in the text: no float rounds it. A text without an
// exponent comes back as it is. The result is empty, so unknown, when the text
// or its plain form is longer than MaxUsageCostBytes.
func plainCost(text string) string {
	if len(text) > MaxUsageCostBytes {
		return ""
	}
	parts := usageCostExponent.FindStringSubmatch(text)
	if parts == nil {
		return text
	}
	digits := strings.TrimLeft(parts[1]+parts[2], "0")
	if digits == "" {
		return "0"
	}
	exponent, err := strconv.Atoi(parts[3])
	if err != nil || exponent < -2*MaxUsageCostBytes || exponent > 2*MaxUsageCostBytes {
		return "" // no plain form within the length bound, and nothing to allocate
	}
	// point is the number of digits that stand before the decimal point.
	point := len(digits) - len(parts[2]) + exponent
	return placePoint(strings.TrimRight(digits, "0"), point)
}

// placePoint writes significant digits, without leading or trailing zeros, with
// point of them before the decimal point; point may lie outside them.
func placePoint(digits string, point int) string {
	switch {
	case point >= len(digits):
		return digits + strings.Repeat("0", point-len(digits))
	case point > 0:
		return digits[:point] + "." + digits[point:]
	}
	return "0." + strings.Repeat("0", -point) + digits
}

func boundedCost(text string) bool {
	if len(text) > MaxUsageCostBytes || !usageCostText.MatchString(text) {
		return false
	}
	cost, err := strconv.ParseFloat(text, 64)
	return err == nil && cost <= MaxUsageCost
}

func (p UsageRecordedPayload) clone() UsageRecordedPayload {
	p.InputTokens, p.OutputTokens = copyCount(p.InputTokens), copyCount(p.OutputTokens)
	return p
}

func validateUsageRecorded(e Event, p UsageRecordedPayload) error {
	if beforeSchema(e, SchemaUsageRecorded) {
		return fmt.Errorf("usage_recorded requires schema %d", SchemaUsageRecorded)
	}
	if e.NodeID == "" || e.NodeRunID == "" {
		return errors.New("usage_recorded requires node and node-run IDs")
	}
	if !p.Known() {
		return errors.New("usage_recorded requires a token count or a cost")
	}
	return validateUsageMembers(p)
}

// validateUsageMembers refuses a payload that Bounded would change.
func validateUsageMembers(p UsageRecordedPayload) error {
	bounded := p.Bounded()
	if (p.InputTokens != nil && bounded.InputTokens == nil) || (p.OutputTokens != nil && bounded.OutputTokens == nil) {
		return errors.New("usage_recorded token count is out of bounds")
	}
	if p.ProviderCost != bounded.ProviderCost || p.Currency != bounded.Currency {
		return errors.New("usage_recorded cost or currency is not valid")
	}
	return nil
}
