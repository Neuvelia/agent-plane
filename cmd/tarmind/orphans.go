package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/store"
)

const orphansName = "runs orphans"

// orphansRequest is the parsed command line of `runs orphans`.
type orphansRequest struct {
	runID    string // empty means every run in the store
	jsonMode bool
	// terminate asks for the explicit termination of the run's confirmed
	// processes, with policy.
	terminate bool
	policy    proctree.Policy
}

// orphansCommand reports recorded processes (ADR-0083 decision 4): it then
// signals nothing and changes no file. With --terminate it stops the confirmed
// processes of one run (decision 5).
func orphansCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	var request orphansRequest
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		request.runID, args = args[0], args[1:]
	}
	fs := newFlagSet(orphansName)
	jsonMode := fs.Bool("json", false, "emit one JSON document")
	dir := fs.String("store-dir", defaultStoreDir, "run store `DIR`")
	terminate := fs.Bool("terminate", false, "stop the confirmed processes of the run")
	grace := cancelGraceFlag(fs)
	if err := parseFlags(fs, args); err != nil || fs.NArg() != 0 {
		return usageError(orphansName, err, *jsonMode || wantsJSON(args), stdout, stderr)
	}
	request.jsonMode, request.terminate = *jsonMode, *terminate
	policy, err := terminationPolicy(ctx, fs, request, *grace)
	if err != nil {
		return usageError(orphansName, err, request.jsonMode, stdout, stderr)
	}
	request.policy = policy
	return dispatchOrphans(ctx, newOrphanTerminator(store.Store{Dir: *dir}), request, stdout, stderr)
}

// dispatchOrphans terminates or reports. Windows has nothing to terminate: it
// answers as the report does.
func dispatchOrphans(ctx context.Context, t orphanTerminator, request orphansRequest, stdout, stderr io.Writer) int {
	if request.terminate && t.reporter.goos != windowsGOOS {
		return terminateOrphans(ctx, t, request, stdout, stderr)
	}
	return runOrphans(ctx, t.reporter, request, stdout, stderr)
}

// terminationPolicy checks the flags of --terminate and binds the grace to the
// second interrupt.
func terminationPolicy(ctx context.Context, fs *flag.FlagSet, request orphansRequest, grace time.Duration) (proctree.Policy, error) {
	graceGiven := false
	fs.Visit(func(f *flag.Flag) { graceGiven = graceGiven || f.Name == "cancel-grace" })
	switch {
	case !request.terminate && graceGiven:
		return proctree.Policy{}, errors.New("--cancel-grace needs --terminate")
	case !request.terminate:
		return proctree.Policy{}, nil
	case request.runID == "":
		return proctree.Policy{}, errors.New("--terminate requires a run ID first")
	}
	t, err := parseTermination(grace, escalation(ctx))
	return t.policy(), err
}

func runOrphans(ctx context.Context, reporter processReporter, request orphansRequest, stdout, stderr io.Writer) int {
	reports, code, err := orphanReports(ctx, reporter, request.runID)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return interruptedCommand(orphansName, ctxErr, request.jsonMode, stdout, stderr)
	}
	if err != nil {
		kind := "internal"
		if code == exitRun {
			kind = "input"
		}
		err = explainUnknownRun(err, request.runID, reporter.store.Dir)
		return commandError(orphansName, "error", kind, err, nil, request.jsonMode, stdout, stderr, code)
	}
	if request.jsonMode {
		return writeJSON(stdout, stderr, cliDocument{Command: orphansName, Status: "ok", Diagnostics: nonNilDiagnostics(nil), ProcessReports: &reports}, exitOK)
	}
	if err := renderProcessReports(stdout, request.runID, reports); err != nil {
		return presentationError(err, stderr)
	}
	return exitOK
}

// orphanReports returns the exit code that goes with its error.
func orphanReports(ctx context.Context, reporter processReporter, runID string) ([]cliProcessReport, int, error) {
	if reporter.goos == windowsGOOS {
		if runID != "" {
			if err := reporter.store.CheckRun(runID); err != nil {
				return nil, exitRun, err
			}
		}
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
	return reports, exitOK, nil
}

// interruptedCommand ends a command whose context was cancelled.
func interruptedCommand(name string, err error, jsonMode bool, stdout, stderr io.Writer) int {
	return commandError(name, "cancelled", "interrupted", err, nil, jsonMode, stdout, stderr, exitInterrupted)
}

// renderProcessReports writes the reports of the run asked for, or of the store
// when runID is empty.
func renderProcessReports(w io.Writer, runID string, reports []cliProcessReport) error {
	if len(reports) == 0 {
		text := "Nothing to report: no process record was found, and no run reads as running or interrupted."
		if runID != "" {
			text = "Nothing to report for run " + runID + ": it has no process record and does not read as running or interrupted."
		}
		_, err := fmt.Fprintln(w, text)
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
// A cancelled report is not an answer: the caller checks ctx.
func showProcessReport(ctx context.Context, runStore store.Store, summary store.Summary) *cliProcessReport {
	status := func() string { return summary.Status }
	report, ok := newProcessReporter(runStore).report(ctx, summary.RunID, status)
	if !ok {
		return nil
	}
	return &report
}
