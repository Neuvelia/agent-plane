package main

import (
	"context"
	"errors"
	"io/fs"
	"runtime"

	"github.com/Neuvelia/tarmind/internal/app/orphans"
	"github.com/Neuvelia/tarmind/internal/store"
)

// processReportState says what kind of answer a run got.
type processReportState string

const (
	// processesRunning: a writer holds the run lock; nothing else is said.
	processesRunning processReportState = "running"
	// processesRunnerAlive: the lock is free and a recorded runner exists, so
	// the run is executed without a log and its processes are not orphans.
	processesRunnerAlive processReportState = "runner_alive"
	processesRecorded    processReportState = "recorded"
	// processesNoRecord: an interrupted run without processes.jsonl.
	processesNoRecord   processReportState = "no_record"
	processesUnreadable processReportState = "unreadable"
	// processesJobObject: Windows writes no record.
	processesJobObject processReportState = "job_object"
)

// cliProcessReport is what `runs orphans` and `runs show` say about one run.
// It prints pids and node IDs, never the boot identity.
type cliProcessReport struct {
	RunID string             `json:"run_id,omitempty"`
	State processReportState `json:"state"`
	// Complete is false when processes may exist that are not listed; absent
	// when the question was not asked (running, job_object).
	Complete *bool               `json:"complete,omitempty"`
	Segments []cliProcessSegment `json:"segments,omitempty"`
	Error    string              `json:"error,omitempty"`
}

type cliProcessSegment struct {
	Runner    orphans.RunnerState `json:"runner"`
	RunnerPID int                 `json:"runner_pid,omitempty"`
	Complete  bool                `json:"complete"`
	Entries   []cliProcessEntry   `json:"entries"`
}

type cliProcessEntry struct {
	Number uint64             `json:"number"`
	Kind   orphans.Kind       `json:"kind"`
	NodeID string             `json:"node_id"`
	State  orphans.EntryState `json:"state"`
	PID    int                `json:"pid,omitempty"`
}

// processReporter reads records and compares them with the machine. It writes
// nothing and signals nothing.
type processReporter struct {
	store      store.Store
	classifier orphans.Classifier
	// goos is runtime.GOOS, replaced in tests of the Windows wording.
	goos string
}

func newProcessReporter(runStore store.Store) processReporter {
	return processReporter{store: runStore, classifier: hostClassifier(store.ProcessRecordVersion), goos: runtime.GOOS}
}

// report answers for one run. status is asked only when the answer depends on
// it. ok is false when there is nothing to say: a finished run without a record.
func (p processReporter) report(ctx context.Context, runID string, status func() string) (report cliProcessReport, ok bool) {
	report.RunID = runID
	locked, err := p.store.RunLocked(runID)
	switch {
	case err != nil:
		return unreadableProcesses(report, err), true
	case locked:
		report.State = processesRunning
		return report, true
	}
	return p.reportRecord(ctx, report, status)
}

// reportRecord is report for a run whose lock is known not to be another
// writer's, such as one the caller holds.
func (p processReporter) reportRecord(ctx context.Context, report cliProcessReport, status func() string) (cliProcessReport, bool) {
	runID := report.RunID
	switch {
	case p.goos == windowsGOOS:
		report.State = processesJobObject
		return report, status() == store.StatusInterrupted
	}
	segments, err := p.classify(ctx, runID)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		report.State, report.Complete = processesNoRecord, new(bool)
		return report, status() == store.StatusInterrupted
	case err != nil:
		return unreadableProcesses(report, err), true
	}
	return recordedProcesses(report, segments), true
}

func (p processReporter) classify(ctx context.Context, runID string) ([]orphans.SegmentReport, error) {
	segments, err := p.store.ReadProcesses(runID)
	if err != nil {
		return nil, err
	}
	return p.classifier.Classify(ctx, recordSegments(segments))
}

func unreadableProcesses(report cliProcessReport, err error) cliProcessReport {
	report.State, report.Complete, report.Error = processesUnreadable, new(bool), err.Error()
	return report
}

// recordedProcesses lists every entry that is not ended, resolved or gone.
func recordedProcesses(report cliProcessReport, segments []orphans.SegmentReport) cliProcessReport {
	report.State = processesRecorded
	if orphans.HasLiveRunner(segments) {
		report.State = processesRunnerAlive
	}
	complete := true
	for _, segment := range segments {
		complete = complete && segment.Complete
		out := cliProcessSegment{Runner: segment.Runner, RunnerPID: segment.RunnerPID, Complete: segment.Complete, Entries: []cliProcessEntry{}}
		for _, e := range segment.Entries {
			if e.State != orphans.Gone {
				out.Entries = append(out.Entries, processEntry(e))
			}
		}
		report.Segments = append(report.Segments, out)
	}
	report.Complete = &complete
	return report
}

func processEntry(e orphans.EntryReport) cliProcessEntry {
	return cliProcessEntry{Number: e.Number, Kind: e.Kind, NodeID: e.NodeID, State: e.State, PID: e.PID}
}

// recordSegments maps the stored form to what is classified (R5).
func recordSegments(stored []store.ProcessSegment) []orphans.Segment {
	segments := make([]orphans.Segment, 0, len(stored))
	for _, s := range stored {
		segment := orphans.Segment{Complete: s.Complete, Closed: s.Closed}
		if r := s.Runner; r != nil {
			segment.Runner = &orphans.Runner{Version: r.Version, PID: r.PID, Host: (*orphans.Host)(r.Host), StartTime: r.StartTime}
		}
		for _, e := range s.Entries {
			segment.Entries = append(segment.Entries, orphans.Entry{
				Number: e.Number, Kind: orphans.Kind(e.Kind), NodeID: e.NodeID, Identity: (*orphans.Identity)(e.Identity),
				Settled: e.Settled(),
			})
		}
		segments = append(segments, segment)
	}
	return segments
}
