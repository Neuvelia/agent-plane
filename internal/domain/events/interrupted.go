package events

import (
	"errors"
	"fmt"
)

// SchemaRunInterrupted is the first event schema (25, ADR-0091, F3.4) with the
// run_interrupted event. A reader of schema 24 or older rejects a newer log as
// an unsupported schema (ADR-0027 decision 3).
const SchemaRunInterrupted = 25

// RunInterrupted is appended once by a runner that stops a resumable run
// without ending it, when the stop begins. It is a run-scoped fact without node
// correlation and is evidence, not state: a run reads as interrupted because it
// has no run_finished and no live writer, with or without this event.
const RunInterrupted Type = "run_interrupted"

// InterruptedHangup is the only reason of run_interrupted: the runner's terminal
// or session went away (SIGHUP).
const InterruptedHangup = "hangup"

// RunInterruptedPayload names why the runner stopped, from a closed vocabulary.
type RunInterruptedPayload struct {
	Reason string `json:"reason"`
}

func (RunInterruptedPayload) eventPayload() {}

func validateRunInterrupted(e Event, p RunInterruptedPayload) error {
	if e.SchemaVersion != 0 && e.SchemaVersion < SchemaRunInterrupted {
		return fmt.Errorf("run_interrupted requires schema %d", SchemaRunInterrupted)
	}
	if e.NodeID != "" || e.NodeRunID != "" || e.AttemptID != "" {
		return errors.New("run_interrupted must not carry node correlation")
	}
	if p.Reason != InterruptedHangup {
		return errors.New("run_interrupted reason is not in the closed vocabulary")
	}
	return nil
}
