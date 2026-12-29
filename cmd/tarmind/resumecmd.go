package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"path/filepath"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/store"
)

const (
	resumeName      = "runs resume"
	resumeErrorKind = "resume"
)

// resumeRequest is the parsed command line of `runs resume`.
type resumeRequest struct {
	runID string
	// storeDir is --store-dir as typed; storeGiven reports that it was.
	storeDir   string
	storeGiven bool
	selection  resume.Selection
	output     runOutput
	// adapters is what the adapter flags of this command line chose.
	adapters adapterFlags
}

func parseResume(args []string, table adapterTable, stdout, stderr io.Writer) (resumeRequest, error) {
	fs := newFlagSet(resumeName)
	jsonMode := fs.Bool("json", false, "emit one JSON document")
	watch := fs.Bool("watch", false, "show events as they occur")
	dir := fs.String("store-dir", defaultStoreDir, "run store `DIR`")
	var approve, reject, retry inputFlags
	var adapters adapterFlags
	adapters.register(fs, table)
	fs.Var(&approve, "approve", "approve the human node `NODE`; repeatable")
	fs.Var(&reject, "reject", "reject the human node `NODE`; repeatable")
	fs.Var(&retry, "retry", "run the uncertain `NODE` again; repeatable")
	runID, err := parseOperand(fs, args, "runs resume requires a run ID first")
	if err != nil {
		return resumeRequest{}, err
	}
	switch {
	case fs.NArg() != 0:
		return resumeRequest{}, errors.New("unexpected positional argument")
	case *jsonMode && *watch:
		return resumeRequest{}, errors.New("--json and --watch cannot be combined")
	}
	if err := adapters.selectByBinary(); err != nil {
		return resumeRequest{}, err
	}
	request := resumeRequest{runID: runID, storeDir: *dir, adapters: adapters, selection: resume.Selection{Retry: retry, Approve: approve, Reject: reject}}
	request.output = runOutput{command: resumeName, jsonMode: *jsonMode, watch: *watch, stdout: stdout, stderr: stderr}
	fs.Visit(func(f *flag.Flag) { request.storeGiven = request.storeGiven || f.Name == "store-dir" })
	return request, nil
}

// errResumeWindows: a live runner cannot be seen there (ADR-0083 decision 8).
var errResumeWindows = errors.New("runs resume is not offered on Windows yet: a runner that still executes the run cannot be seen there (ADR-0083 decision 8, F3.4a)")

// resumeCommand is `tarmind runs resume` (F3.3 FR1) on the platform goos.
func resumeCommand(ctx context.Context, goos string, args []string, stdout, stderr io.Writer) int {
	// Nodes, the watch renderer and the store warn while the run executes.
	stderr = &lockedWriter{w: stderr}
	request, err := parseResume(args, adaptersWithin(configBoundary(ctx)), stdout, stderr)
	if err != nil {
		return usageError(resumeName, err, wantsJSON(args), stdout, stderr)
	}
	request.output.decorate = func(document *cliDocument) { document.RunID = events.RunID(request.runID) }
	if goos == windowsGOOS {
		return request.output.fail(request.failureOf(refused(errResumeWindows)))
	}
	// Resolved now: the command changes its working directory later.
	dir, err := filepath.Abs(request.storeDir)
	if err != nil {
		return request.output.fail(request.failureOf(err))
	}
	runStore := store.Store{Dir: dir}
	held, err := runStore.Reopen(request.runID)
	if err != nil {
		return request.output.fail(request.failureOf(reopenFailure(err)))
	}
	// Releases the lock on every path that appends nothing.
	defer func() { _ = held.Close() }()
	prepared, leave, err := request.prepare(ctx, goos, runStore, held)
	defer leave()
	// A cancelled check can look like anything, and a cancelled resume must not
	// append; so the interruption is what is reported.
	if ctx.Err() != nil {
		return request.output.fail(startFailure(&interruptedError{err: ctx.Err()}))
	}
	if err != nil {
		return request.output.fail(request.failureOf(err))
	}
	return prepared.execute(ctx)
}
