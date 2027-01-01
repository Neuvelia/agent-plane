package usage

import (
	"math/big"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// Tokens is a total of one token count over several calls.
type Tokens struct {
	// Known reports that at least one call recorded the count.
	Known bool
	Total int64
	// Incomplete reports that a call that counts is left out of Total.
	Incomplete bool
}

// Cost is a node's cost total.
type Cost struct {
	// Total is a plain decimal; empty when no call recorded a cost or the
	// costs are not added.
	Total string
	// Currency is the code of Total; empty when the call reported none.
	Currency string
	// NotAdded reports costs that are not added: they are not proven to come
	// from one adapter in one node run and in one currency.
	NotAdded bool
	// Incomplete reports that a call that counts recorded no cost.
	Incomplete bool
}

func inputOf(u events.UsageRecordedPayload) *int64  { return u.InputTokens }
func outputOf(u events.UsageRecordedPayload) *int64 { return u.OutputTokens }

func sumTokens(calls []Call, of func(events.UsageRecordedPayload) *int64, partial bool) Tokens {
	total := Tokens{Incomplete: partial}
	for _, c := range calls {
		n := of(c.Usage)
		if n == nil {
			total.Incomplete = true
			continue
		}
		total.Known, total.Total = true, total.Total+*n
	}
	return total
}

func sumCost(calls []Call, partial bool) Cost {
	var priced []Call
	for _, c := range calls {
		if c.Usage.ProviderCost != "" {
			priced = append(priced, c)
		}
	}
	cost := Cost{Incomplete: partial || len(priced) < len(calls)}
	switch {
	case len(priced) == 0:
		return cost
	case len(priced) > 1 && !addable(priced):
		cost.NotAdded = true
		return cost
	}
	amounts := make([]string, len(priced))
	for i, c := range priced {
		amounts[i] = c.Usage.ProviderCost
	}
	cost.Total, cost.Currency = addDecimals(amounts), strings.ToUpper(priced[0].Usage.Currency)
	return cost
}

// addable reports that the record proves one adapter and one currency for
// every call: the same node run, so the same process and configuration, the
// same tier adapter and the same currency code.
func addable(calls []Call) bool {
	first := calls[0]
	for _, c := range calls {
		if c.Usage.Currency == "" || !strings.EqualFold(c.Usage.Currency, first.Usage.Currency) ||
			c.NodeRunID != first.NodeRunID || c.adapter != first.adapter {
			return false
		}
	}
	return true
}

// addDecimals adds plain non-negative decimals exactly, as integers of the
// longest fraction. The amounts passed the bounds of usage_recorded.
func addDecimals(amounts []string) string {
	scale := 0
	for _, a := range amounts {
		_, fraction, _ := strings.Cut(a, ".")
		scale = max(scale, len(fraction))
	}
	sum := new(big.Int)
	for _, a := range amounts {
		whole, fraction, _ := strings.Cut(a, ".")
		n, ok := new(big.Int).SetString(whole+fraction+strings.Repeat("0", scale-len(fraction)), 10)
		if !ok {
			return ""
		}
		sum.Add(sum, n)
	}
	digits := sum.String()
	if scale == 0 {
		return digits
	}
	if pad := scale + 1 - len(digits); pad > 0 {
		digits = strings.Repeat("0", pad) + digits
	}
	return digits[:len(digits)-scale] + "." + digits[len(digits)-scale:]
}
