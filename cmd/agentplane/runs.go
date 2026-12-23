package main

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"agentplane/internal/store"
)

const defaultStoreDir = ".agentplane/runs"

// runsCommand reads the local run store (ADR-0019). It never executes a graph.
func runsCommand(sub string, args []string, stdout, stderr io.Writer) int {
	name := "runs " + sub
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	jsonMode := fs.Bool("json", false, "emit one JSON document")
	dir := fs.String("store-dir", defaultStoreDir, "run store directory")
	var runID string
	if sub == "show" {
		if len(args) == 0 || args[0] == "" || args[0][0] == '-' {
			return usageError(name, errors.New("runs show requires a run ID first"), wantsJSON(args), stdout, stderr)
		}
		runID, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return usageError(name, err, *jsonMode || wantsJSON(args), stdout, stderr)
	}
	runStore := store.Store{Dir: *dir}
	if sub == "list" {
		runs, err := runStore.List()
		if err != nil {
			return commandError(name, "error", "internal", err, nil, *jsonMode, stdout, stderr, exitInternal)
		}
		if *jsonMode {
			return writeJSON(stdout, stderr, cliDocument{Command: name, Status: "ok", Diagnostics: nonNilDiagnostics(nil), Runs: &runs}, exitOK)
		}
		for _, r := range runs {
			if _, err := fmt.Fprintf(stdout, "%s  %s  %-11s %s  %d events%s%s\n", r.RunID, r.StartedAt.Format("2006-01-02T15:04:05Z"), r.Status, r.GraphID, r.EventCount, sourceSuffix(r), resumeSuffix(r.ResumeCount)); err != nil {
				return presentationError(err, stderr)
			}
		}
		return exitOK
	}
	record, err := runStore.Read(runID)
	if err != nil {
		return commandError(name, "error", "input", err, nil, *jsonMode, stdout, stderr, exitRun)
	}
	if *jsonMode {
		evs := record.Events
		artifacts := listArtifacts(runStore, runID, evs)
		return writeJSON(stdout, stderr, cliDocument{Command: name, Status: record.Summary.Status, GraphID: record.Summary.GraphID, Diagnostics: nonNilDiagnostics(nil), Events: &evs, Artifacts: &artifacts, Truncated: record.Summary.Truncated, ResumeCount: record.Summary.ResumeCount}, exitOK)
	}
	renderer := newEventRenderer(stdout, stderr, false)
	for _, event := range record.Events {
		if err := renderer.Event(event); err != nil {
			return presentationError(err, stderr)
		}
	}
	if err := renderShowFooter(stdout, record.Summary.ResumeCount, listArtifacts(runStore, runID, record.Events)); err != nil {
		return presentationError(err, stderr)
	}
	if record.Summary.Truncated {
		if _, err := fmt.Fprintln(stderr, "warning: event log ends with an incomplete line"); err != nil {
			return presentationError(err, stderr)
		}
	}
	return exitOK
}

// sourceSuffix renders the optional repository provenance of a stored run as
// "  branch@shortcommit"; it is empty for runs that recorded none.
func sourceSuffix(r store.Summary) string {
	commit := r.RepoCommit
	if len(commit) > 12 {
		commit = commit[:12]
	}
	switch {
	case r.RepoBranch != "" && commit != "":
		return "  " + r.RepoBranch + "@" + commit
	case commit != "":
		return "  @" + commit
	case r.RepoBranch != "":
		return "  " + r.RepoBranch
	}
	return ""
}

// resumeSuffix renders how often a stored run was resumed; it is empty for a
// run that never was, so its line reads as before.
func resumeSuffix(count int) string {
	if count == 0 {
		return ""
	}
	return fmt.Sprintf("  resumed %dx", count)
}

// renderShowFooter prints what "runs show" adds after the events: the resume
// count, when the run has one, and the artifacts.
func renderShowFooter(w io.Writer, resumes int, artifacts []cliArtifact) error {
	if resumes > 0 {
		if _, err := fmt.Fprintf(w, "resume count: %d\n", resumes); err != nil {
			return err
		}
	}
	return renderArtifacts(w, artifacts)
}
