package main

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"syscall"
	"testing"

	"github.com/Neuvelia/tarmind/internal/app/orphans"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/store"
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
		"windows":   {windowsGOOS, heldSegments{err: errors.New("not asked")}, resume.ProcessRecordNotKept},
		"no record": {linuxGOOS, heldSegments{err: fs.ErrNotExist}, resume.ProcessRecordAbsent},
		"unsafe":    {linuxGOOS, heldSegments{err: store.ErrProcessRecordUnsafe}, resume.ProcessRecordUnreadable},
		"read":      {linuxGOOS, heldSegments{}, resume.ProcessRecordRead},
	} {
		facts, err := processFactsOf(t, c.goos, c.held)
		if err != nil || facts.Record != c.want {
			t.Fatalf("%s: %+v %v", name, facts, err)
		}
	}
	// A failed read can be repaired or retried, and a lock that is gone is a
	// mistake of the caller: neither is a fact about the record.
	for _, failure := range []error{syscall.EACCES, syscall.EIO, syscall.EMFILE, store.ErrReopeningClosed} {
		facts, err := processFactsOf(t, linuxGOOS, heldSegments{err: failure})
		if !errors.Is(err, failure) || facts.Record != resume.ProcessRecordNotObserved {
			t.Fatalf("%v: %+v %v", failure, facts, err)
		}
	}
}

// oneOrphan is a machine on which the recorded runner is gone and the recorded
// process lives.
type oneOrphan struct{ orphan orphans.Process }

func (oneOrphan) Host() (orphans.Host, error) { return orphans.Host{BootID: "boot"}, nil }

func (o oneOrphan) Process(pid int) (orphans.Process, error) {
	if pid != o.orphan.PID {
		return orphans.Process{}, orphans.ErrNoProcess
	}
	return o.orphan, nil
}

func (o oneOrphan) Groups(context.Context, []int) (map[int]orphans.Group, error) {
	return map[int]orphans.Group{o.orphan.PID: {Members: []orphans.Process{o.orphan}}}, nil
}

func TestResumeFactsOfACommandThatCannotReadItsOwnGroupNameNoStoppableProcess(t *testing.T) {
	start := uint64(1)
	held := heldSegments{segments: []store.ProcessSegment{{
		Complete: true,
		Runner:   &store.ProcessRunner{Version: store.ProcessRecordVersion, PID: 10, Host: &proctree.Host{BootID: "boot"}, StartTime: &start},
		Entries:  []store.ProcessEntry{{Number: 1, Kind: store.ProcessShell, NodeID: "n", Identity: &proctree.Identity{PID: 20, Start: 2}}},
	}}}
	table := oneOrphan{orphans.Process{Identity: orphans.Identity{PID: 20, Start: 2}, Group: 20, Live: true}}
	reporter := processReporter{classifier: orphans.Classifier{Table: table, Version: store.ProcessRecordVersion}, goos: linuxGOOS}
	for name, c := range map[string]struct {
		groupsErr error
		want      resume.ProcessFindingKind
	}{
		"group read":   {nil, resume.FindingStoppableOrphan},
		"group unread": {syscall.EACCES, resume.FindingOrphan},
	} {
		facts, err := resumeProcessFacts(context.Background(), reporter, held, func() ([]int, error) { return nil, c.groupsErr })
		if err != nil || !slices.Equal(facts.Findings, []resume.ProcessFinding{{Kind: c.want, PID: 20}}) {
			t.Fatalf("%s: %+v %v", name, facts, err)
		}
	}
}
