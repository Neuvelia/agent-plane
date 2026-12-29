package events

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

const (
	AttemptStarted  Type = "attempt_started"
	AttemptInput    Type = "attempt_input"
	AttemptFinished Type = "attempt_finished"
)

// AttemptStartedPayload opens one attempt. Number counts the attempts that ran,
// so a tier attempt skipped by an early escalation has no number.
type AttemptStartedPayload struct {
	Number      int `json:"number"`
	MaxAttempts int `json:"max_attempts"`
	// Tier is the 1-based tier of the loop's ladder that runs the attempt, and
	// Adapter the adapter it names. Both exist from SchemaAttemptTier (F1.6b,
	// ADR-0066) and are absent for a loop without tiers.
	Tier    int    `json:"tier,omitempty"`
	Adapter string `json:"adapter,omitempty"`
	// Model is the model the tier's configuration names; absent when the tier
	// names none. It is never taken from provider output.
	Model string `json:"model,omitempty"`
	// EscalationReason is set on the first attempt of a tier after the first.
	EscalationReason EscalationReason `json:"escalation_reason,omitempty"`
}

// AttemptInputPayload is an observable summary, not a replayable provider input.
type AttemptInputPayload struct {
	TaskFingerprint        string    `json:"task_fingerprint"`
	IntendedScope          []string  `json:"intended_scope"`
	ScopePresent           bool      `json:"scope_present"`
	ContextRefsPresent     bool      `json:"context_refs_present"`
	EnvironmentRefsPresent bool      `json:"environment_refs_present"`
	ReferencesOmitted      bool      `json:"references_omitted"`
	ScopeOmitted           bool      `json:"scope_omitted"`
	PreviousAttemptID      AttemptID `json:"previous_attempt_id,omitempty"`
	PreviousCheckID        string    `json:"previous_check_id,omitempty"`
}
type AttemptFinishedPayload struct {
	Outcome string `json:"outcome"`
	CheckID string `json:"check_id,omitempty"`
	// DurationMS is the attempt's own time (SchemaAttemptDuration). Absent
	// means not recorded, which is not the same as zero.
	DurationMS *int64 `json:"duration_ms,omitempty"`
}

func (AttemptStartedPayload) eventPayload()  {}
func (AttemptInputPayload) eventPayload()    {}
func (AttemptFinishedPayload) eventPayload() {}
func validateAttempt(e Event) error {
	if e.SchemaVersion != 0 && e.SchemaVersion < 6 {
		return errors.New("attempt facts require schema 6")
	}
	if e.AttemptID == "" || e.NodeRunID == "" {
		return errors.New("attempt fact requires attempt and node-run IDs")
	}
	switch p := e.Payload.(type) {
	case AttemptStartedPayload:
		if p.Number < 1 || p.Number > p.MaxAttempts || p.MaxAttempts > 10 {
			return errors.New("invalid attempt budget")
		}
		if err := validateAttemptTier(e, p); err != nil {
			return err
		}
	case AttemptInputPayload:
		hash, err := hex.DecodeString(p.TaskFingerprint)
		if err != nil || len(hash) != 32 || strings.ToLower(p.TaskFingerprint) != p.TaskFingerprint {
			return errors.New("invalid task fingerprint")
		}
		if len(p.TaskFingerprint) != 64 || !p.ScopePresent || (p.PreviousAttemptID == "") != (p.PreviousCheckID == "") {
			return errors.New("invalid attempt input summary")
		}
		if len(p.IntendedScope) > 32 {
			return errors.New("too many intended scope entries")
		}
		size := 0
		for _, s := range p.IntendedScope {
			if !utf8.ValidString(s) || len(s) > 512 {
				return errors.New("invalid intended scope entry")
			}
			size += len(s)
		}
		if size > 1024 {
			return errors.New("intended scope exceeds summary budget")
		}
		b, _ := json.Marshal(p)
		if len(b) > 8192 {
			return errors.New("attempt input summary too large")
		}
	case AttemptFinishedPayload:
		if err := validateAttemptDuration(e, p); err != nil {
			return err
		}
		switch p.Outcome {
		case "accepted", "rejected", "needs_intervention":
			if p.CheckID == "" {
				return errors.New("checked outcome requires check ID")
			}
		case "execution_error", "cancelled":
		case "timeout":
			if err := requireCancelSchema(e, "timeout attempt outcome"); err != nil {
				return err
			}
		default:
			return errors.New("invalid attempt outcome")
		}
	}
	return nil
}

// AttemptCheckResults filters detached full results without inventing old attempts.
func AttemptCheckResults(trace []Event, run RunID, node NodeRunID, attempt AttemptID) []CheckResult {
	if attempt == "" {
		return nil
	}
	var selected []Event
	for _, e := range trace {
		if e.AttemptID == attempt {
			selected = append(selected, e)
		}
	}
	return CheckResults(selected, run, node)
}
