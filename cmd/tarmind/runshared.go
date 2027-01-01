package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"

	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// What `run` and `runs resume` share: the runtime options, the executor, the
// watch view, the closing of the writer, the exit code and the output.

// runOutput is where and how a command that executes a run reports.
type runOutput struct {
	command         string
	jsonMode, watch bool
	stdout, stderr  io.Writer
	// decorate adds what only this command reports to every JSON document; nil
	// adds nothing.
	decorate func(*cliDocument)
	// jobs makes the jobs of the worktrees of the run.
	jobs jobsSource
}

func (o runOutput) write(document cliDocument, code int) int {
	document.Command = o.command
	if o.decorate != nil {
		o.decorate(&document)
	}
	return writeJSON(o.stdout, o.stderr, document, code)
}

// runFailure is why a command ends without a run result.
type runFailure struct {
	exit        int
	status      string
	problem     *cliError
	diagnostics []graph.Diagnostic
}

// fail reports f. An interrupted command exits 130 even when that cannot be
// written, like an interrupted run (execute).
func (o runOutput) fail(f runFailure) int {
	code := o.reportFailure(f)
	if f.exit == exitInterrupted {
		return exitInterrupted
	}
	return code
}

func (o runOutput) reportFailure(f runFailure) int {
	if o.jsonMode {
		return o.write(cliDocument{Status: f.status, Diagnostics: nonNilDiagnostics(f.diagnostics), Error: f.problem}, f.exit)
	}
	if f.problem != nil {
		prefix := ""
		if f.exit == exitUsage {
			prefix = o.command + ": "
		}
		message := prefix + f.problem.Message
		if f.exit == exitUsage {
			message += "\n" + usageHint(o.command)
		}
		if _, err := fmt.Fprintln(o.stderr, message); err != nil {
			return presentationError(err, o.stderr)
		}
	}
	if err := renderDiagnostics(o.stderr, f.diagnostics); err != nil {
		return presentationError(err, o.stderr)
	}
	return f.exit
}

// runComposition is what the runtime options of a run are composed from.
type runComposition struct {
	graphPath   string
	def         *graph.Definition
	material    storedMaterial
	redactions  []string
	term        termination
	concurrency int
	decisions   runtime.DecisionProvider
	policyMode  graph.PolicyMode
	isolation   isolationFlags

	recordValues, recordDiffs, keepShellLogs, keepCheckOutput, resumable bool
}

// shownReport holds the permissions report that --json carries in the document.
type shownReport struct {
	report *permissions.Report
	// warnings are the preflight warnings that --json carries in the document.
	warnings []graph.Diagnostic
}

// options composes everything but the store side of the run and prints the
// notices of the flags that keep content. An error is a usage error.
func (c runComposition) options(o runOutput) (runtime.Options, *shownReport, error) {
	opts := runtime.Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}, MaxConcurrency: c.concurrency, LogRedactions: c.redactions, Decisions: c.decisions, RecordValues: c.recordValues, SecretResolver: secretResolver(), RunMetadata: runMetadataFor(c.graphPath), TimeLimits: c.term.limits()}
	configureSecretScan(&opts)
	opts.StoredMaterial = c.material
	// The report is the last preflight step: text goes to stderr before any
	// event is shown; --json carries it in the run document instead.
	shown := &shownReport{}
	opts.Policy = runPolicy(c.policyMode, reportTo(o.stderr))
	opts.PreflightWarnings = func(warnings []graph.Diagnostic) error { return renderDiagnostics(o.stderr, warnings) }
	if o.jsonMode {
		opts.Policy.Report = func(report permissions.Report) error { shown.report = &report; return nil }
		opts.PreflightWarnings = func(warnings []graph.Diagnostic) error { shown.warnings = warnings; return nil }
	}
	if err := c.isolation.configure(c.def, &opts); err != nil {
		return runtime.Options{}, nil, err
	}
	configureAttemptDiffs(c.recordDiffs, c.def, &opts)
	announceRecordDiffs(c.recordDiffs, o.stderr)
	announceKeepShellLogs(c.keepShellLogs, o.stderr)
	announceKeepCheckOutput(c.keepCheckOutput, o.stderr)
	announceResumable(c.resumable, o.stderr)
	return opts, shown, nil
}

// composeExecutor is the executor of a command that selects adapters by flag or,
// for a resume, by the launch manifest.
func composeExecutor(def *graph.Definition, chosen *adapterFlags, policy proctree.Policy, record processRecorders) runtime.Executor {
	if adapters := chosen.adapters(); adapters != nil {
		return nodeExecutor{agents: agent.Executor{Adapters: adapters, Remedy: chosen.remedy}, policy: policy, record: record}
	}
	return selectExecutor(def, chosen.table.cliRemedy, policy, record)
}

// runJob is one composed execution.
type runJob struct {
	options runtime.Options
	shown   *shownReport
	writer  persister // nil without a store
	// storeDir is the store as the operator named it, for messages.
	storeDir    string
	executor    func(processRecorders) runtime.Executor
	start       func(context.Context, runtime.Executor, runtime.Options) (run.Result, error)
	diagnostics []graph.Diagnostic
}

// finishedRun is a run that returned, with the error of its persistence.
type finishedRun struct {
	result  run.Result
	err     error
	persist error
}

// execute runs job under the watch view, closes its writer and presents the
// result. An interrupted run exits 130 even when its result cannot be written:
// after a hangup the output is usually gone.
func (o runOutput) execute(ctx context.Context, job runJob) int {
	runCtx, watch := o.startWatch(ctx, &job.options)
	defer watch.stop()
	done := o.start(runCtx, job)
	code := o.conclude(job, done, watch)
	if id := suspendedRunID(ctx, done); id != "" {
		o.announceSuspended(job, id, o.jsonMode || done.err != nil)
	}
	if ctx.Err() != nil && runExitCode(done) == exitInterrupted {
		return exitInterrupted
	}
	return code
}

// suspendedRunID is the run that a hangup left interrupted; empty for any other
// end, and when the log may not say so.
func suspendedRunID(ctx context.Context, done finishedRun) events.RunID {
	if done.result.State == run.RunInterrupted && done.persist == nil {
		return done.result.RunID
	}
	var interrupted *interruptedError
	if errors.As(done.err, &interrupted) && run.IsHangup(context.Cause(ctx)) {
		return interrupted.resumed
	}
	return ""
}

// announceSuspended says how to continue a run that a hangup interrupted. named
// adds the line that names the event, for an output that did not show it.
// Usually nobody reads this any more: a failed write changes nothing.
func (o runOutput) announceSuspended(job runJob, id events.RunID, named bool) {
	if named {
		_, _ = fmt.Fprintln(o.stderr, interruptedText(events.InterruptedHangup))
	}
	_, _ = fmt.Fprintf(o.stderr, "Run %s is not finished. To continue it: tarmind runs resume %s --store-dir %s\n", id, id, shellQuote(job.storeDir))
}

// conclude finishes the watch view and presents what the run did.
func (o runOutput) conclude(job runJob, done finishedRun, watch watchView) int {
	if watch.finish != nil {
		if err := watch.finish(done.result.Events); err != nil {
			return presentationError(err, o.stderr)
		}
	}
	if done.err != nil {
		return o.fail(startFailure(done.err))
	}
	return o.present(job, done)
}

// start runs job and closes its writer.
func (o runOutput) start(ctx context.Context, job runJob) finishedRun {
	// The record is switched on before the executors are composed.
	record := recordProcesses(job.writer, o.stderr)
	record = record.isolation(job.options.Workspaces, o.jobs)
	result, err := job.start(ctx, job.executor(record), job.options)
	if job.writer != nil {
		if closeErr := job.writer.Close(); closeErr != nil && result.PersistError == nil {
			result.PersistError = closeErr
		}
	}
	done := finishedRun{result: result, err: err}
	// A persistence failure never hides what the run did: the result is still
	// shown, and the command exits 1 with the run ID and the partial log path.
	if err == nil && result.PersistError != nil {
		done.persist = fmt.Errorf("run %s was not persisted (a partial log may exist under %s): %w", result.RunID, filepath.Join(job.storeDir, string(result.RunID)), result.PersistError)
	}
	return done
}

// The status words a command reports when it could not run or finish a run.
const (
	statusError   = "error"
	statusInvalid = "invalid"
)

// startFailure maps what the runtime returns when it appended nothing, or, with
// *runtime.ResumeStoppedError, started nothing.
func startFailure(err error) runFailure {
	var preflight *run.PreflightError
	var stopped *runtime.ResumeStoppedError
	var interrupted *interruptedError
	var refusal *resume.Refusal
	switch {
	case errors.As(err, &refusal): // of the runtime, the last check of a resume
		problem := refusalLists(refusal)
		problem.Message = refusal.Error()
		return runFailure{exit: exitRun, status: statusError, problem: problem}
	case errors.As(err, &interrupted):
		status := string(run.RunCancelled)
		if interrupted.resumed != "" {
			status = string(run.RunInterrupted)
		}
		return runFailure{exit: exitInterrupted, status: status, problem: &cliError{Kind: "interrupted", Message: err.Error()}}
	case errors.As(err, &preflight):
		return runFailure{exit: exitGraph, status: statusInvalid, diagnostics: preflight.Diagnostics.Diagnostics}
	case errors.As(err, &stopped):
		return runFailure{exit: exitRun, status: statusError, problem: &cliError{Kind: resumeErrorKind, Message: err.Error()}}
	}
	return runFailure{exit: exitInternal, status: statusError, problem: &cliError{Kind: "internal", Message: err.Error()}}
}

// watchView is the --watch rendering of one run; finish is nil without it. stop
// ends what the view started.
type watchView struct {
	finish func([]events.Event) error
	stop   func()
}

// startWatch connects the live view to options and returns the run's context.
func (o runOutput) startWatch(ctx context.Context, options *runtime.Options) (context.Context, watchView) {
	if !o.watch {
		return ctx, watchView{stop: func() {}}
	}
	watchCtx, cancelWatch := context.WithCancel(ctx)
	live := make(chan events.Event)
	options.LiveEvents = live
	replay := make(chan []events.Event, 1)
	done, failed := make(chan error, 1), make(chan struct{})
	stopped := cancelOnFailedOutput(watchCtx, failed, newHangupWait(o.stdout, o.stderr), cancelWatch)
	go func() {
		renderer := newEventRenderer(o.stdout, o.stderr, true)
		done <- renderWatchEvents(renderer, live, replay, func() { close(failed) })
	}()
	finish := func(retained []events.Event) error {
		close(live)
		replay <- retained
		return awaitWatchOutput(ctx, done, watchOutputGrace)
	}
	return watchCtx, watchView{finish: finish, stop: func() { cancelWatch(); <-stopped }}
}

// cancelOnFailedOutput cancels the run once its output failed, unless the signal
// of a closed terminal does it first. It waits beside the renderer, which must go
// on taking events. The returned channel closes when it is done, at the latest
// when ctx ends.
func cancelOnFailedOutput(ctx context.Context, failed <-chan struct{}, wait hangupWait, cancel context.CancelFunc) <-chan struct{} {
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case <-failed:
			if !wait.cancelled(ctx) {
				cancel()
			}
		case <-ctx.Done():
		}
	}()
	return stopped
}

// runExitCode is the exit code of a run that returned (F0.7, F3.4 Q4).
func runExitCode(done finishedRun) int {
	switch {
	case done.persist != nil:
		return exitInternal
	case done.result.State == run.RunSucceeded:
		return exitOK
	case done.result.State == run.RunInterrupted:
		return exitInterrupted
	case done.result.State != run.RunCancelled:
		return exitRun
	case done.result.Reason == run.CancelRunTimeout:
		return exitRunTimeout
	}
	return exitInterrupted
}

func (o runOutput) present(job runJob, done finishedRun) int {
	code := runExitCode(done)
	if o.jsonMode {
		document := documentForRun(done.result, slices.Concat(job.diagnostics, job.shown.warnings))
		document.Permissions = job.shown.report
		if done.persist != nil {
			document.Error = &cliError{Kind: "internal", Message: done.persist.Error()}
		}
		return o.write(document, code)
	}
	if err := o.renderResult(done); err != nil {
		return presentationError(err, o.stderr)
	}
	return code
}

// renderResult is the text output after the run.
func (o runOutput) renderResult(done finishedRun) error {
	if !o.watch {
		if err := newEventRenderer(o.stdout, o.stderr, false).replay(done.result.Events); err != nil {
			return err
		}
	}
	if done.result.Failure != nil {
		if err := renderFailure(o.stderr, done.result.Failure); err != nil {
			return err
		}
	}
	if done.persist != nil {
		if _, err := fmt.Fprintln(o.stderr, done.persist); err != nil {
			return err
		}
	}
	return renderIsolation(o.stderr, done.result.Isolation)
}
