package orphans

import "github.com/Neuvelia/tarmind/internal/domain/resume"

// ResumeFacts says what the reports of a record that was read mean for a resume
// (ADR-0083 decision 7). A confirmed process counts as stoppable exactly when
// Select would pick it; protected are the groups that are never signalled.
func ResumeFacts(segments []SegmentReport, protected []int) resume.ProcessFacts {
	facts := resume.ProcessFacts{Record: resume.ProcessRecordRead}
	add := func(kind resume.ProcessFindingKind, pid int) {
		facts.Findings = append(facts.Findings, resume.ProcessFinding{Kind: kind, PID: pid})
	}
	for _, segment := range segments {
		switch segment.Runner {
		case RunnerAlive:
			add(resume.FindingLiveRunner, segment.RunnerPID)
		case RunnerUnverifiable:
			add(resume.FindingUnverifiableRunner, segment.RunnerPID)
		}
		if segment.ThisBoot && !segment.Complete {
			add(resume.FindingIncompleteRecord, 0)
		}
		for _, entry := range segment.Entries {
			if kind, found := entryFinding(segment.Runner, entry, protected); found {
				add(kind, entry.PID)
			}
		}
	}
	return facts
}

// entryFinding has none for a process that is gone or ended with its boot.
func entryFinding(runner RunnerState, e EntryReport, protected []int) (resume.ProcessFindingKind, bool) {
	switch e.State {
	case Confirmed:
		if skipReason(runner, e, protected) != "" {
			return resume.FindingOrphan, true
		}
		return resume.FindingStoppableOrphan, true
	case LeaderGone:
		return resume.FindingLeaderGone, true
	case Unidentified:
		return resume.FindingUnidentified, true
	case Unverifiable:
		return resume.FindingUnverifiableProcess, true
	}
	return 0, false
}
