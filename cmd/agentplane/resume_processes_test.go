package main

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"testing"

	"agentplane/internal/app/orphans"
	"agentplane/internal/domain/resume"
	"agentplane/internal/store"
)

type heldSegments struct {
	segments []store.ProcessSegment
	err      error
}

func (h heldSegments) Processes() ([]store.ProcessSegment, error) { return h.segments, h.err }

func processFactsOf(t *testing.T, goos string, held heldRecord) (resume.ProcessFacts, error) {
	t.Helper()
	reporter := processReporter{classifier: orphans.Classifier{Table: deadTable{}, Version: store.ProcessRecordVersion}, goos: goos}
	return resumeProcessFacts(context.Background(), reporter, held, func() ([]int, error) { return nil, nil })
}

// deadTable is a machine whose facts cannot be read.
type deadTable struct{ orphans.ProcessTable }

func (deadTable) Host() (orphans.Host, error) { return orphans.Host{}, errors.New("unreadable") }

func TestResumeProcessFactsSayWhatCouldBeLookedAt(t *testing.T) {
	for name, c := range map[string]struct {
		goos string
		held heldSegments
		want resume.ProcessRecordState
	}{
		"windows":    {windowsGOOS, heldSegments{err: errors.New("not asked")}, resume.ProcessRecordNotKept},
		"no record":  {linuxGOOS, heldSegments{err: fs.ErrNotExist}, resume.ProcessRecordAbsent},
		"unsafe":     {linuxGOOS, heldSegments{err: store.ErrProcessRecordUnsafe}, resume.ProcessRecordUnreadable},
		"read error": {linuxGOOS, heldSegments{err: errors.New("input/output error")}, resume.ProcessRecordUnreadable},
		"read":       {linuxGOOS, heldSegments{}, resume.ProcessRecordRead},
	} {
		facts, err := processFactsOf(t, c.goos, c.held)
		if err != nil || facts.Record != c.want {
			t.Fatalf("%s: %+v %v", name, facts, err)
		}
	}
	// A lock that is gone is a mistake of the caller, not an unreadable record.
	if facts, err := processFactsOf(t, linuxGOOS, heldSegments{err: store.ErrReopeningClosed}); err == nil || facts.Record != resume.ProcessRecordNotObserved {
		t.Fatalf("%+v %v", facts, err)
	}
}

func TestResumeAdvisesNoCommandWhenItsOwnGroupCannotBeRead(t *testing.T) {
	findings := []resume.ProcessFinding{{Kind: resume.FindingStoppableOrphan, PID: 4}, {Kind: resume.FindingLeaderGone, PID: 5}}
	nothingStoppable(findings)
	want := []resume.ProcessFinding{{Kind: resume.FindingOrphan, PID: 4}, {Kind: resume.FindingLeaderGone, PID: 5}}
	if !slices.Equal(findings, want) {
		t.Fatalf("%+v", findings)
	}
}
