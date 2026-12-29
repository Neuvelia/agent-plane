package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/Neuvelia/tarmind/internal/app/orphans"
)

var outcomeExplanations = map[terminationOutcome]string{
	outcomeGraceful:      "ended after the request",
	outcomeForced:        "did not end on the request and was killed",
	outcomeAlreadyExited: "had no live member left",
	outcomeLeaked:        "members survived the kill; run the command again later",
	outcomeLeaderGone:    "ownership could no longer be proven, so no further signal was sent; it may already have been signalled and may still run",
	outcomeUnverifiable:  "a signal could not be sent",
	outcomeRefused:       "it is, or may be, the process group of this command or of its parent; nothing was sent",
	outcomeNotAttempted:  "interrupted before anything was signalled",
}

var skipExplanations = map[orphans.SkipReason]string{
	orphans.SkipRunnerNotOver:  "its runner cannot be shown to be over",
	orphans.SkipProtectedGroup: "it is the process group of this command or of its parent",
}

func writeTermination(answer cliTermination, code int, jsonMode bool, stdout, stderr io.Writer) int {
	if jsonMode {
		status := map[int]string{exitOK: "ok", exitInternal: "failed", exitInterrupted: "cancelled"}[code]
		return writeJSON(stdout, stderr, cliDocument{Command: orphansName, Status: status, Diagnostics: nonNilDiagnostics(nil), Termination: &answer}, code)
	}
	if err := renderTermination(stdout, answer); err != nil {
		return presentationError(err, stderr)
	}
	return code
}

// renderTermination writes one line per entry. Node IDs are quoted: the record
// is an untrusted file.
func renderTermination(w io.Writer, answer cliTermination) error {
	var text strings.Builder
	fmt.Fprintf(&text, "termination of the recorded processes of run %s\n", answer.RunID)
	for _, group := range answer.Groups {
		for _, e := range group.Entries {
			fmt.Fprintf(&text, "  %s node %q pid %d: %s (%s)\n", e.Kind, e.NodeID, group.PID, group.Outcome, outcomeExplanations[group.Outcome])
		}
	}
	for _, e := range answer.LeftAlone {
		why, ok := skipExplanations[e.Reason]
		if !ok {
			why = entryExplanations[e.State]
		}
		fmt.Fprintf(&text, "  left alone: %s node %q%s: %s (%s)\n", e.Kind, e.NodeID, pidText(e.PID), e.State, why)
	}
	switch {
	case !answer.Record:
		text.WriteString("  no process record: nothing to stop\n")
	case !answer.Complete:
		text.WriteString("  the record is incomplete: other processes may exist\n")
	}
	if answer.Record && len(answer.Groups) == 0 {
		text.WriteString("  no recorded process group was signalled\n")
	}
	_, err := io.WriteString(w, text.String())
	return err
}
