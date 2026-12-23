package main

import (
	"context"
	"flag"
	"fmt"
	"io"

	"agentplane/internal/store"
)

const orphansName = "runs orphans"

// orphansRequest is the parsed command line of `runs orphans`.
type orphansRequest struct {
	runID    string // empty means every run in the store
	jsonMode bool
}

// orphansCommand reports recorded processes (ADR-0083 decision 4). It only
// reports: it signals nothing and changes no file.
func orphansCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	var request orphansRequest
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		request.runID, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet(orphansName, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	jsonMode := fs.Bool("json", false, "emit one JSON document")
	dir := fs.String("store-dir", defaultStoreDir, "run store directory")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return usageError(orphansName, err, *jsonMode || wantsJSON(args), stdout, stderr)
	}
	request.jsonMode = *jsonMode
	return runOrphans(ctx, newProcessReporter(store.Store{Dir: *dir}), request, stdout, stderr)
}

func runOrphans(ctx context.Context, reporter processReporter, request orphansRequest, stdout, stderr io.Writer) int {
	reports, code, err := orphanReports(ctx, reporter, request.runID)
	if err != nil {
		kind := "internal"
		if code == exitRun {
			kind = "input"
		}
		return commandError(orphansName, "error", kind, err, nil, request.jsonMode, stdout, stderr, code)
	}
	if request.jsonMode {
		return writeJSON(stdout, stderr, cliDocument{Command: orphansName, Status: "ok", Diagnostics: nonNilDiagnostics(nil), ProcessReports: &reports}, exitOK)
	}
	if err := renderProcessReports(stdout, reports); err != nil {
		return presentationError(err, stderr)
	}
	return exitOK
}

// orphanReports returns the exit code that goes with its error.
func orphanReports(ctx context.Context, reporter processReporter, runID string) ([]cliProcessReport, int, error) {
	if reporter.goos == "windows" {
		return []cliProcessReport{{RunID: runID, State: processesJobObject}}, exitOK, nil
	}
	ids := []string{runID}
	var err error
	code := exitRun
	if runID == "" {
		code = exitInternal
		ids, err = reporter.store.RunIDs()
	} else {
		err = reporter.store.CheckRun(runID)
	}
	if err != nil {
		return nil, code, err
	}
	reports := []cliProcessReport{}
	for _, id := range ids {
		if report, ok := reporter.report(ctx, id, func() string { return reporter.store.Status(id) }); ok {
			reports = append(reports, report)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, exitInterrupted, err
	}
	return reports, exitOK, nil
}

func renderProcessReports(w io.Writer, reports []cliProcessReport) error {
	if len(reports) == 0 {
		_, err := fmt.Fprintln(w, "Nothing to report: no process record was found, and no run reads as running or interrupted.")
		return err
	}
	for _, report := range reports {
		if err := renderProcessReport(w, report); err != nil {
			return err
		}
	}
	return nil
}

// showProcessReport is the report `runs show` adds, or nil when there is
// nothing to say about the run.
func showProcessReport(runStore store.Store, summary store.Summary) *cliProcessReport {
	status := func() string { return summary.Status }
	report, ok := newProcessReporter(runStore).report(context.Background(), summary.RunID, status)
	if !ok {
		return nil
	}
	return &report
}
