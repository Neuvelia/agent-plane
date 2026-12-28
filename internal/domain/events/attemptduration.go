package events

import (
	"errors"
	"fmt"
)

// SchemaAttemptDuration is the first event schema (26, ADR-0093) whose
// attempt_finished may carry duration_ms, the attempt's own time: from
// attempt_started until its worker returned. A reader of schema 25 or older
// rejects a newer log as an unsupported schema (ADR-0027 decision 3).
const SchemaAttemptDuration = 26

// validateAttemptDuration accepts an absent duration on every schema and a
// present one, zero included, only from SchemaAttemptDuration.
func validateAttemptDuration(e Event, p AttemptFinishedPayload) error {
	if p.DurationMS == nil {
		return nil
	}
	if e.SchemaVersion != 0 && e.SchemaVersion < SchemaAttemptDuration {
		return fmt.Errorf("attempt_finished duration_ms requires schema %d", SchemaAttemptDuration)
	}
	if *p.DurationMS < 0 {
		return errors.New("attempt duration_ms must not be negative")
	}
	return nil
}
