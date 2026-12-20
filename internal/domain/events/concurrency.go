package events

import (
	"errors"
	"fmt"
)

// SchemaRunMaxConcurrency is the first event schema (19, ADR-0064 decision 4,
// #209 slice B) whose run_started carries max_concurrency: the per-run bound on
// concurrently running nodes that the run used. A reader of schema 18 or older
// rejects a newer log with "unsupported event schema version", so an older
// build reports such a run as unsupported (ADR-0027 decision 3).
const SchemaRunMaxConcurrency = 19

// validateRunMaxConcurrency accepts an absent max_concurrency (zero) on every
// schema and a present one only from schema 19, where it must be at least 1.
func validateRunMaxConcurrency(e Event, p RunStartedPayload) error {
	if p.MaxConcurrency == 0 {
		return nil
	}
	if e.SchemaVersion != 0 && e.SchemaVersion < SchemaRunMaxConcurrency {
		return fmt.Errorf("run_started max_concurrency requires schema %d", SchemaRunMaxConcurrency)
	}
	if p.MaxConcurrency < 1 {
		return errors.New("run_started max_concurrency must be at least 1")
	}
	return nil
}
