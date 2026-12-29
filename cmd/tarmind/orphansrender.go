package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/Neuvelia/tarmind/internal/app/orphans"
)

const jobObjectText = "On Windows the Job Object ends a runner's child processes with the runner; no process record is written."

// entryExplanations says what each listed state means. "gone" entries are not
// listed.
var entryExplanations = map[orphans.EntryState]string{
	orphans.Confirmed:    "the recorded process group still has a live member and belongs to this run",
	orphans.LeaderGone:   "the leader is gone and its group number has live members, which may be another program's",
	orphans.OtherBoot:    "recorded under another boot identity (a reboot, or a store from another machine)",
	orphans.Unidentified: "a process may have been started and cannot be identified",
	orphans.Unverifiable: "cannot be verified on this machine",
}

// renderProcessReport writes the human form of one run's report.
func renderProcessReport(w io.Writer, report cliProcessReport) error {
	var text strings.Builder
	if report.State == processesJobObject {
		text.WriteString(jobObjectText + "\n")
	} else {
		fmt.Fprintf(&text, "processes of run %s: %s\n", report.RunID, processHeadline(report))
	}
	for _, segment := range report.Segments {
		writeProcessSegment(&text, segment)
	}
	if report.Segments != nil && !*report.Complete {
		text.WriteString("  the record is incomplete: other processes may exist\n")
	}
	if canTerminate(report) {
		fmt.Fprintf(&text, "  to stop the confirmed processes, with the same --store-dir: tarmind runs orphans %s --terminate\n", report.RunID)
	}
	_, err := io.WriteString(w, text.String())
	return err
}

func processHeadline(report cliProcessReport) string {
	switch report.State {
	case processesRunning:
		return "the run is running"
	case processesRunnerAlive:
		return "the run is still being executed without a log; its processes are not orphans"
	case processesNoRecord:
		return "no process record"
	case processesUnreadable:
		return "the process record cannot be used: " + report.Error
	}
	return "recorded processes"
}

// writeProcessSegment quotes node IDs: the record is an untrusted file.
func writeProcessSegment(text *strings.Builder, segment cliProcessSegment) {
	pid := ""
	if segment.RunnerPID != 0 {
		pid = fmt.Sprintf(", pid %d", segment.RunnerPID)
	}
	fmt.Fprintf(text, "  runner %s%s\n", segment.Runner, pid)
	if len(segment.Entries) == 0 {
		text.WriteString("    no recorded process is left to report\n")
	}
	for _, e := range segment.Entries {
		fmt.Fprintf(text, "    %s node %q%s: %s (%s)\n", e.Kind, e.NodeID, pidText(e.PID), e.State, entryExplanations[e.State])
	}
}

// pidText is empty for an entry without an identity.
func pidText(pid int) string {
	if pid == 0 {
		return ""
	}
	return fmt.Sprintf(" pid %d", pid)
}

// canTerminate says whether `--terminate` has something to act on: a confirmed
// entry whose runner is over, and no runner of the run alive.
func canTerminate(report cliProcessReport) bool {
	if report.State != processesRecorded {
		return false
	}
	for _, segment := range report.Segments {
		for _, e := range segment.Entries {
			if segment.Runner == orphans.RunnerOver && e.State == orphans.Confirmed {
				return true
			}
		}
	}
	return false
}
