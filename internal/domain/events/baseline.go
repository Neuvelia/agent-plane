package events

import (
	"errors"
	"fmt"
)

// SchemaBaselineCheck is the first event schema (23, ADR-0067 decision 6, F1.4c)
// with baseline_check. A reader of schema 22 or older rejects a newer log as an
// unsupported schema (ADR-0027 decision 3).
const SchemaBaselineCheck = 23

// BaselineCheck records the one run of a loop's Gate before its first attempt.
// It is a fact of the node run and carries no attempt ID.
const BaselineCheck Type = "baseline_check"

// MaxBaselineReason bounds baseline_check.reason in bytes, like a Check Result
// reason.
const MaxBaselineReason = 512

// Exit statuses by which a shell reports a command it could not run.
const (
	exitNotExecutable   = 126
	exitCommandNotFound = 127
)

// Diagnostic codes on node_finished of a node whose baseline gave no
// classification, so no baseline_check exists: the check exceeded its own time
// limit, was ended by a signal, or failed in another way.
const (
	CodeBaselineTimeout = "E_BASELINE_CHECK_TIMEOUT"
	CodeBaselineSignal  = "E_BASELINE_CHECK_SIGNAL"
	CodeBaselineError   = "E_BASELINE_CHECK_ERROR"
)

// BaselineClassification says what a baseline proved, from a closed set.
type BaselineClassification string

// The three classifications. Red lets attempt 1 start, after the golden proof of
// a loop that asks for one; the other two are also the failure kind of the node
// they stop (ADR-0067 decision 3).
const (
	BaselineRed         BaselineClassification = "red"
	BaselineGreen       BaselineClassification = "baseline_green"
	BaselineCheckBroken BaselineClassification = "check_broken"
)

// ClassifyBaseline maps the exit status of a baseline to its classification.
func ClassifyBaseline(exitCode int) BaselineClassification {
	switch exitCode {
	case 0:
		return BaselineGreen
	case exitNotExecutable, exitCommandNotFound:
		return BaselineCheckBroken
	}
	return BaselineRed
}

// BaselineCheckPayload is the outcome of a baseline. Check and ExitCode are
// absent only when the check could not start. Reason explains a classification
// that stops the node and is absent on red, where Check has its own. Golden is
// the proof that followed a red baseline, absent when the loop asks for none or
// the proof gave no classification.
type BaselineCheckPayload struct {
	Classification BaselineClassification `json:"classification"`
	ExitCode       *int                   `json:"exit_code,omitempty"`
	Reason         string                 `json:"reason,omitempty"`
	Check          *CheckResult           `json:"check,omitempty"`
	Golden         *GoldenResult          `json:"golden,omitempty"`
}

func (BaselineCheckPayload) eventPayload() {}

// Clone returns a copy that shares no pointer or slice with p.
func (p BaselineCheckPayload) Clone() BaselineCheckPayload {
	p.ExitCode = cloneInt(p.ExitCode)
	if p.Check != nil {
		check := CloneGate(*p.Check)
		p.Check = &check
	}
	if p.Golden != nil {
		p.Golden = p.Golden.clone()
	}
	return p
}

// Validate checks that the classification, exit code and Check Result agree.
func (p BaselineCheckPayload) Validate() error {
	switch p.Classification {
	case BaselineRed:
		if p.Reason != "" {
			return errors.New("a red baseline has no reason of its own")
		}
	case BaselineGreen, BaselineCheckBroken:
		if !validText(p.Reason, MaxBaselineReason) {
			return errors.New("a baseline that stops the node requires a bounded reason")
		}
	default:
		return fmt.Errorf("unknown baseline classification %q", p.Classification)
	}
	if err := p.validateCheck(); err != nil {
		return err
	}
	return p.validateGolden()
}

func (p BaselineCheckPayload) validateGolden() error {
	if p.Golden == nil {
		return nil
	}
	if p.Classification != BaselineRed {
		return errors.New("only a red baseline has a golden proof")
	}
	return p.Golden.validate()
}

func (p BaselineCheckPayload) validateCheck() error {
	if p.Check == nil && p.ExitCode == nil {
		if p.Classification != BaselineCheckBroken {
			return errors.New("only check_broken may have no check result")
		}
		return nil
	}
	if err := validateTestCheck(p.Check, p.ExitCode); err != nil {
		return err
	}
	if ClassifyBaseline(*p.ExitCode) != p.Classification {
		return errors.New("inconsistent baseline exit code")
	}
	return nil
}

// validateTestCheck checks a test_command Check Result against the exit code
// recorded beside it.
func validateTestCheck(check *CheckResult, exitCode *int) error {
	if check == nil || exitCode == nil {
		return errors.New("a check result and its exit code belong together")
	}
	if check.Kind != CheckTestCommand {
		return errors.New("a recorded check result must be a test_command check")
	}
	if err := check.Validate(); err != nil {
		return err
	}
	if *check.Evidence[0].ExitCode != *exitCode {
		return errors.New("inconsistent check exit code")
	}
	return nil
}

func validateBaselineCheck(e Event, p BaselineCheckPayload) error {
	if e.SchemaVersion != 0 && e.SchemaVersion < SchemaBaselineCheck {
		return fmt.Errorf("baseline_check requires schema %d", SchemaBaselineCheck)
	}
	if e.NodeRunID == "" || e.AttemptID != "" {
		return errors.New("baseline_check requires a node run and no attempt")
	}
	if p.Golden != nil && e.SchemaVersion != 0 && e.SchemaVersion < SchemaGoldenResult {
		return fmt.Errorf("baseline_check golden requires schema %d", SchemaGoldenResult)
	}
	return p.Validate()
}
