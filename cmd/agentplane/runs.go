package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"agentplane/internal/store"
)

const defaultStoreDir = ".agentplane/runs"

// runsCommand reads the local run store (ADR-0019). It never executes a graph.
func runsCommand(ctx context.Context, sub string, args []string, stdout, stderr io.Writer) int {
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
	request := runsRequest{name: name, store: store.Store{Dir: *dir}, jsonMode: *jsonMode}
	if sub == "list" {
		return listRuns(request, stdout, stderr)
	}
	return showRun(ctx, request, runID, stdout, stderr)
}

// runsRequest is the parsed command line of `runs list` or `runs show`.
type runsRequest struct {
	name     string
	store    store.Store
	jsonMode bool
}

func listRuns(request runsRequest, stdout, stderr io.Writer) int {
	runs, err := request.store.List()
	if err != nil {
		return commandError(request.name, "error", "internal", err, nil, request.jsonMode, stdout, stderr, exitInternal)
	}
	if request.jsonMode {
		return writeJSON(stdout, stderr, cliDocument{Command: request.name, Status: "ok", Diagnostics: nonNilDiagnostics(nil), Runs: &runs}, exitOK)
	}
	for _, r := range runs {
		if _, err := fmt.Fprintf(stdout, "%s  %s  %-11s %s  %d events%s\n", r.RunID, r.StartedAt.Format("2006-01-02T15:04:05Z"), r.Status, r.GraphID, r.EventCount, sourceSuffix(r)); err != nil {
			return presentationError(err, stderr)
		}
	}
	return exitOK
}

func showRun(ctx context.Context, request runsRequest, runID string, stdout, stderr io.Writer) int {
	record, err := request.store.Read(runID)
	if err != nil {
		return commandError(request.name, "error", "input", err, nil, request.jsonMode, stdout, stderr, exitRun)
	}
	processes := showProcessReport(ctx, request.store, record.Summary)
	if err := ctx.Err(); err != nil {
		return interruptedCommand(request.name, err, request.jsonMode, stdout, stderr)
	}
	if !request.jsonMode {
		return renderStoredRun(request.store, record, processes, stdout, stderr)
	}
	evs := record.Events
	artifacts := listArtifacts(request.store, runID, evs)
	return writeJSON(stdout, stderr, cliDocument{Command: request.name, Status: record.Summary.Status, GraphID: record.Summary.GraphID, Diagnostics: nonNilDiagnostics(nil), Events: &evs, Artifacts: &artifacts, Processes: processes, Truncated: record.Summary.Truncated}, exitOK)
}

// renderStoredRun replays a stored run for a person; the process report and the
// truncation warning go to stderr.
func renderStoredRun(runStore store.Store, record store.Record, processes *cliProcessReport, stdout, stderr io.Writer) int {
	renderer := newEventRenderer(stdout, stderr, false)
	for _, event := range record.Events {
		if err := renderer.Event(event); err != nil {
			return presentationError(err, stderr)
		}
	}
	if err := renderArtifacts(stdout, listArtifacts(runStore, record.Summary.RunID, record.Events)); err != nil {
		return presentationError(err, stderr)
	}
	if processes != nil {
		if err := renderProcessReport(stderr, *processes); err != nil {
			return presentationError(err, stderr)
		}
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
