package main

import (
	"context"
	"fmt"
	"io"

	"github.com/Neuvelia/tarmind/internal/app/orphans"
)

// reportOrphansOnServeStart prints at most one line about processes that may
// have outlived their runner (ADR-0083 decision 4). It reads lock files and
// processes.jsonl only, never an event log. A cancelled ctx is the server
// shutting down; nothing is printed then. A failure never stops serve.
func reportOrphansOnServeStart(ctx context.Context, reporter processReporter, stderr io.Writer) {
	tally, err := orphanTally(ctx, reporter)
	line := ""
	switch {
	case ctx.Err() != nil:
		return
	case err != nil:
		line = "warning: process records could not be checked"
	case tally != (orphans.Tally{}):
		line = fmt.Sprintf("process records: %d confirmed orphan process(es), %d unproven, %d incomplete record(s) of this boot; run `tarmind runs orphans` with the same --store-dir",
			tally.Confirmed, tally.Unproven, tally.Incomplete)
	}
	if line != "" {
		_, _ = fmt.Fprintln(stderr, line) // a lost line has nowhere to be reported
	}
}

// orphanTally skips a run whose lock is held or cannot be probed, and a record
// that cannot be read: `runs orphans` names those. Only the lock of a run with a
// record is probed; the record is read again afterwards, so that a writer that
// finished in between is seen.
func orphanTally(ctx context.Context, reporter processReporter) (orphans.Tally, error) {
	var tally orphans.Tally
	ids, err := reporter.store.RunIDs()
	if err != nil {
		return tally, err
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		if _, err := reporter.store.ReadProcesses(id); err != nil {
			continue
		}
		if locked, err := reporter.store.RunLocked(id); err != nil || locked {
			continue
		}
		if segments, err := reporter.classify(ctx, id); err == nil {
			tally.Add(segments)
		}
	}
	return tally, nil
}
