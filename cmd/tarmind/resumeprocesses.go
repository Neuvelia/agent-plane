package main

import (
	"context"
	"errors"
	"io/fs"

	"github.com/Neuvelia/tarmind/internal/app/orphans"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/store"
)

// heldRecord is a reopened run whose lock the caller holds.
type heldRecord interface {
	Processes() ([]store.ProcessSegment, error)
}

// resumeProcessFacts is what `runs resume` (F3.3 T4b-2) tells the planner about
// the processes of the run it holds (ADR-0083 decision 7). protected names the
// groups that are never signalled, as for `runs orphans --terminate`. It writes
// nothing and signals nothing. A record that cannot be read is an error, because
// the operator can repair it or try again; only one that is unusable by its
// nature (store.ErrProcessRecordUnsafe) lets the resume go on with a warning.
func resumeProcessFacts(ctx context.Context, reporter processReporter, held heldRecord, protected func() ([]int, error)) (resume.ProcessFacts, error) {
	if reporter.goos == windowsGOOS {
		return resume.ProcessFacts{Record: resume.ProcessRecordNotKept}, nil
	}
	stored, err := held.Processes()
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return resume.ProcessFacts{Record: resume.ProcessRecordAbsent}, nil
	case errors.Is(err, store.ErrProcessRecordUnsafe):
		return resume.ProcessFacts{Record: resume.ProcessRecordUnreadable}, nil
	case err != nil:
		return resume.ProcessFacts{}, err
	}
	reports, err := reporter.classifier.Classify(ctx, recordSegments(stored))
	if err != nil {
		return resume.ProcessFacts{}, err
	}
	groups, groupsErr := protected()
	facts := orphans.ResumeFacts(reports, groups)
	if groupsErr != nil {
		nothingStoppable(facts.Findings)
	}
	return facts, nil
}

// nothingStoppable: a command that cannot read its own group signals nothing, so
// it is not advised.
func nothingStoppable(findings []resume.ProcessFinding) {
	for i := range findings {
		if findings[i].Kind == resume.FindingStoppableOrphan {
			findings[i].Kind = resume.FindingOrphan
		}
	}
}
