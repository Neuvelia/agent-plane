package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Neuvelia/tarmind/internal/store"
)

const defaultStoreDir = ".tarmind/runs"

// runsCommand reads the local run store (ADR-0019). It never executes a graph.
func runsCommand(ctx context.Context, sub string, args []string, stdout, stderr io.Writer) int {
	name := "runs " + sub
	fs := newFlagSet(name)
	jsonMode := fs.Bool("json", false, "emit one JSON document")
	dir := fs.String("store-dir", defaultStoreDir, "run store `DIR`")
	runID, err := parseRunsArgs(fs, sub, args)
	if err != nil || fs.NArg() != 0 {
		return usageError(name, err, *jsonMode || wantsJSON(args), stdout, stderr)
	}
	request := runsRequest{name: name, store: store.Store{Dir: *dir}, jsonMode: *jsonMode}
	if sub == "list" {
		if flagGiven(fs, "store-dir") {
			warnMissingStore(*dir, stderr)
		}
		return listRuns(request, stdout, stderr)
	}
	return showRun(ctx, request, runID, stdout, stderr)
}

// parseRunsArgs parses the flags; `runs show` takes a run ID first.
func parseRunsArgs(fs *flag.FlagSet, sub string, args []string) (string, error) {
	if sub != "show" {
		return "", parseFlags(fs, args)
	}
	return parseOperand(fs, args, "runs show requires a run ID first")
}

// runsRequest is the parsed command line of `runs list` or `runs show`.
type runsRequest struct {
	name     string
	store    store.Store
	jsonMode bool
}

// flagGiven reports whether the command line set the flag name.
func flagGiven(fs *flag.FlagSet, name string) bool {
	given := false
	fs.Visit(func(f *flag.Flag) { given = given || f.Name == name })
	return given
}

// warnMissingStore tells a person that the store they named does not exist or
// that they named none. An
// empty list stays a success: the exit code and stdout are contracts. The
// default store is not reported, because it is missing until the first run.
func warnMissingStore(dir string, stderr io.Writer) {
	// A failed warning changes nothing in the list, so it is not an error.
	if dir == "" { // names nothing, but filepath.Abs would make it the current directory
		_, _ = fmt.Fprintln(stderr, "warning: --store-dir is empty, so no runs are listed; name a store directory")
		return
	}
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		_, _ = fmt.Fprintf(stderr, "warning: the store directory %s does not exist, so it holds no runs; check --store-dir\n", shownDirectory(dir))
	}
}

// shownDirectory is dir for a message: absolute, because a wrong working
// directory is a common reason for a missing store.
func shownDirectory(dir string) string {
	if absolute, err := filepath.Abs(dir); err == nil {
		dir = absolute
	}
	return terminalSafe(dir)
}

// unknownRunError is an unknown run ID as a person reads it: it adds the store
// that was searched and what to do.
type unknownRunError struct {
	runID, storeDir string
	cause           error
}

func (e *unknownRunError) Error() string {
	return fmt.Sprintf("run %s: no such run in the store %s; check the ID with `tarmind runs list` on the same store, or name another store with --store-dir", e.runID, shownDirectory(e.storeDir))
}

func (e *unknownRunError) Unwrap() error { return e.cause }

// explainUnknownRun returns err unless it says that the store holds no run
// runID. A malformed ID keeps its own error: no store can hold it.
func explainUnknownRun(err error, runID, storeDir string) error {
	unknown := errors.Is(err, store.ErrNoRun) || errors.Is(err, store.ErrRunNotFound)
	if !unknown || !store.ValidRunID(runID) {
		return err
	}
	return &unknownRunError{runID: runID, storeDir: storeDir, cause: err}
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
		if _, err := fmt.Fprintf(stdout, "%s  %s  %-11s %s  %d events%s%s\n", r.RunID, r.StartedAt.Format("2006-01-02T15:04:05Z"), r.Status, r.GraphID, r.EventCount, sourceSuffix(r), resumeSuffix(r.ResumeCount)); err != nil {
			return presentationError(err, stderr)
		}
	}
	return exitOK
}

func showRun(ctx context.Context, request runsRequest, runID string, stdout, stderr io.Writer) int {
	record, err := request.store.Read(runID)
	if err != nil {
		err = explainUnknownRun(err, runID, request.store.Dir)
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
	used := usageDocument(storedUsage(record))
	return writeJSON(stdout, stderr, cliDocument{Command: request.name, Status: record.Summary.Status, GraphID: record.Summary.GraphID, Diagnostics: nonNilDiagnostics(nil), Events: &evs, Artifacts: &artifacts, Usage: used, Processes: processes, Truncated: record.Summary.Truncated, ResumeCount: record.Summary.ResumeCount}, exitOK)
}

// renderStoredRun replays a stored run for a person; the process report and the
// truncation warning go to stderr.
func renderStoredRun(runStore store.Store, record store.Record, processes *cliProcessReport, stdout, stderr io.Writer) int {
	if err := newEventRenderer(stdout, stderr, false).replay(record.Events); err != nil {
		return presentationError(err, stderr)
	}
	if err := renderShowFooter(stdout, record.Summary.ResumeCount, listArtifacts(runStore, record.Summary.RunID, record.Events)); err != nil {
		return presentationError(err, stderr)
	}
	if err := renderUsage(stdout, storedUsage(record)); err != nil {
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
