package events

import (
	"errors"
	"fmt"
)

// SchemaGoldenResult is the first event schema (28, ADR-0067 decision 6, F1.4c)
// whose baseline_check may carry the golden proof. A reader of schema 27 or
// older rejects a newer log as an unsupported schema (ADR-0027 decision 3).
const SchemaGoldenResult = 28

// GoldenClassification says what a golden proof showed, from a closed set.
type GoldenClassification string

// The three classifications. Green lets attempt 1 start; the other two are also
// the failure kind of the node they stop (ADR-0067 decision 4).
const (
	GoldenGreen         GoldenClassification = "green"
	GoldenCheckUnproven GoldenClassification = "check_unproven"
	GoldenBroken        GoldenClassification = "golden_broken"
)

// GoldenResult is the outcome of the golden proof of a red baseline. Check and
// ExitCode are absent when no check ran: a patch that could not be read or
// applied, or a check that could not start. Reason explains a classification
// that stops the node and is absent on green, where Check has its own. It holds
// nothing of the patch.
type GoldenResult struct {
	Classification GoldenClassification `json:"classification"`
	ExitCode       *int                 `json:"exit_code,omitempty"`
	Reason         string               `json:"reason,omitempty"`
	Check          *CheckResult         `json:"check,omitempty"`
}

// clone returns a copy that shares no pointer or slice with r.
func (r GoldenResult) clone() *GoldenResult {
	r.ExitCode = cloneInt(r.ExitCode)
	if r.Check != nil {
		check := CloneGate(*r.Check)
		r.Check = &check
	}
	return &r
}

// validate checks that the classification, exit code and Check Result agree.
func (r GoldenResult) validate() error {
	switch r.Classification {
	case GoldenGreen:
		if r.Reason != "" || r.Check == nil {
			return errors.New("a green golden proof has a check result and no reason of its own")
		}
	case GoldenCheckUnproven, GoldenBroken:
		if !validText(r.Reason, MaxBaselineReason) {
			return errors.New("a golden proof that stops the node requires a bounded reason")
		}
	default:
		return fmt.Errorf("unknown golden classification %q", r.Classification)
	}
	return r.validateCheck()
}

func (r GoldenResult) validateCheck() error {
	if r.Check == nil && r.ExitCode == nil {
		return nil // green was refused above
	}
	if r.Classification == GoldenBroken {
		return errors.New("golden_broken has no check result: no check ran")
	}
	if err := validateTestCheck(r.Check, r.ExitCode); err != nil {
		return err
	}
	if (r.Classification == GoldenGreen) != (*r.ExitCode == 0) {
		return errors.New("inconsistent golden exit code")
	}
	return nil
}
