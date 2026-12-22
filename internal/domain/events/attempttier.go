package events

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// SchemaAttemptTier is the first event schema (21, ADR-0066 decision 7, F1.6b)
// whose attempt_started may carry tier, adapter, model and escalation_reason:
// the position of the attempt on its loop's tier ladder. A log written before
// it, and every loop without tiers, decodes with the fields absent; a reader of
// schema 20 or older rejects a newer log as an unsupported schema (ADR-0027
// decision 3).
const SchemaAttemptTier = 21

const (
	// maxAttemptTiers is the loop budget bound: every tier holds at least one
	// attempt (ADR-0014, ADR-0066 decision 3).
	maxAttemptTiers = 10
	// MaxAttemptTierText bounds the adapter and model names of one attempt.
	MaxAttemptTierText = 256
)

// EscalationReason says why a loop moved to its next tier, from a closed set.
type EscalationReason string

// The two escalation reasons (ADR-0066 decision 7).
const (
	EscalationTierExhausted     EscalationReason = "tier_exhausted"
	EscalationIdenticalEvidence EscalationReason = "identical_evidence"
)

// validateAttemptTier accepts an absent tier on every schema and a present one
// only from SchemaAttemptTier.
func validateAttemptTier(e Event, p AttemptStartedPayload) error {
	if p.Tier == 0 {
		return requireNoTierFacts(p)
	}
	if e.SchemaVersion != 0 && e.SchemaVersion < SchemaAttemptTier {
		return fmt.Errorf("attempt_started tier requires schema %d", SchemaAttemptTier)
	}
	// Every earlier tier ran at least one attempt before this one.
	if p.Tier < 1 || p.Tier > maxAttemptTiers || p.Tier > p.Number {
		return errors.New("invalid attempt tier")
	}
	if strings.TrimSpace(p.Adapter) == "" || !validTierText(p.Adapter) || !validTierText(p.Model) {
		return errors.New("invalid attempt adapter or model")
	}
	return validateEscalation(p)
}

func requireNoTierFacts(p AttemptStartedPayload) error {
	if p.Adapter != "" || p.Model != "" || p.EscalationReason != "" {
		return errors.New("attempt adapter, model and escalation_reason require a tier")
	}
	return nil
}

func validateEscalation(p AttemptStartedPayload) error {
	switch p.EscalationReason {
	case "":
		return nil
	case EscalationTierExhausted, EscalationIdenticalEvidence:
		if p.Tier == 1 {
			return errors.New("the first tier has no escalation reason")
		}
		return nil
	}
	return fmt.Errorf("unknown escalation reason %q", p.EscalationReason)
}

func validTierText(text string) bool {
	return len(text) <= MaxAttemptTierText && utf8.ValidString(text)
}
