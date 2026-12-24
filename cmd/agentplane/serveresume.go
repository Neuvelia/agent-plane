package main

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"

	"agentplane/internal/api"
	"agentplane/internal/canonpath"
	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/resume"
	"agentplane/internal/runtime"
	"agentplane/internal/store"
)

// POST /runs/{id}/resume (F3.3 T9): the resume of `runs resume`, composed for a
// process that executes several runs at once and whose own limits are ceilings.

// decidedByRequest is the comment recorded with a decision of the request body.
const decidedByRequest = "decided by the resume request"

// serveResumer resumes the runs of one `serve`.
type serveResumer struct {
	store  store.Store
	config serveRunOptions
	// goos is the platform `serve` runs on.
	goos string
}

func resumer(runStore store.Store, config serveRunOptions) api.ResumeFunc {
	return serveResumer{store: runStore, config: config, goos: goruntime.GOOS}.resume
}

// resume checks, composes and executes one resume (api.ResumeFunc).
func (s serveResumer) resume(ctx context.Context, request api.ResumeRequest, resumed *api.ResumedRun, decisions runtime.DecisionProvider) error {
	if s.goos == windowsGOOS {
		return resumeRefusalOf(ctx, loadedResume{}, refused(errResumeWindows))
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	held, err := s.store.Reopen(request.RunID)
	if err != nil {
		return resumeRefusalOf(ctx, loadedResume{}, reopenFailure(err))
	}
	// Releases the lock on every path that appends nothing.
	defer func() { _ = held.Close() }()
	host := &serveHost{config: s.config, dir: dir}
	selection := resume.Selection{Retry: request.Retry, Approve: request.Approve, Reject: request.Reject}
	checked, leave, err := resumeCheck{host: host, store: s.store, held: held, selection: selection, goos: s.goos}.run(ctx)
	defer leave()
	switch {
	case ctx.Err() != nil: // a cancelled check can look like anything
		return resumeRefusalOf(ctx, checked.loaded, &interruptedError{ctx.Err()})
	case err != nil:
		return resumeRefusalOf(ctx, checked.loaded, host.reword(err))
	}
	job := servedResume{held: held, checked: checked, request: request, resumed: resumed, decisions: decisions, selection: selection}
	return s.execute(ctx, job)
}

// servedResume is a checked resume and the run of the server it becomes.
type servedResume struct {
	held      *store.Reopening
	checked   checkedResume
	selection resume.Selection
	request   api.ResumeRequest
	resumed   *api.ResumedRun
	decisions runtime.DecisionProvider
}

// execute composes the run like a started one and runs it. The store write
// comes first and a client sees an event only after it is durable (ADR-0019).
func (s serveResumer) execute(ctx context.Context, job servedResume) error {
	loaded, planned := job.checked.loaded, job.checked.planned
	composition := resumedComposition(loaded, planned)
	composition.decisions = job.decisions
	composition.concurrency = min(composition.concurrency, s.config.concurrency)
	// The notices of the flags were printed when `serve` started.
	opts, _, err := composition.options(runOutput{jsonMode: true, stderr: io.Discard})
	if err != nil {
		return resumeRefusalOf(ctx, loaded, refusedSetting(err))
	}
	opts.CancelHandle = job.request.Cancel
	warnings := &lockedWriter{w: s.warnings()}
	writer := wireResume(s.store, job.held, loaded, &opts, warnings)
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	opts.Persist = func(e events.Event) error {
		if werr := writer.Append(e); werr != nil {
			stop()
			return werr
		}
		return job.resumed.Sink(e)
	}
	record := recordProcesses(writer, warnings)
	record.isolation(opts.Workspaces)
	if err := api.BeginRun(ctx); err != nil { // the client left: append nothing
		_ = writer.Close()
		return resumeRefusalOf(ctx, loaded, &interruptedError{err})
	}
	job.resumed.Open(loaded.log, apiWarnings(resumeWarnings(planned.plan, job.selection)))
	executor := serveExecutor(loaded.graph.def, s.config.agents, loaded.launch.term.policy(), record)
	result, err := resumeStart(loaded, planned, decidedByRequest)(runCtx, executor, opts)
	if closeErr := writer.Close(); closeErr != nil && result.PersistError == nil {
		result.PersistError = closeErr
	}
	switch {
	case err != nil:
		return resumeRefusalOf(ctx, loaded, err)
	case result.PersistError != nil:
		return &api.StorageError{Err: result.PersistError}
	}
	return nil
}

func (s serveResumer) warnings() io.Writer {
	if s.config.warnings == nil {
		return io.Discard
	}
	return s.config.warnings
}

func apiWarnings(warnings []cliWarning) []api.ResumeWarning {
	converted := make([]api.ResumeWarning, 0, len(warnings))
	for _, w := range warnings {
		converted = append(converted, api.ResumeWarning{Code: string(w.Code), PIDs: append([]int{}, w.PIDs...), Text: w.Text})
	}
	return converted
}

// serveHost is the resume in `serve`: it never changes its directory or
// environment, never runs what the manifest names and never widens its own
// limits.
type serveHost struct {
	config serveRunOptions
	// dir is the directory `serve` works in.
	dir string
	// elsewhere reports a recorded workspace that exists and is another one.
	elsewhere bool
}

// settle keeps the recorded run timeout, record and keep flags and isolation.
// The cancel grace and the second interrupt are those of `serve`, whose
// shutdown is built on them; the policy mode is the strictest one known and the
// redactions are those of both.
func (h *serveHost) settle(launch *restoredLaunch, log []events.Event) {
	term := h.config.term
	term.runTimeout = launch.manifest.RunTimeout
	launch.term = term
	launch.policyMode = strictestMode(log, launch.policyMode, h.config.policyMode)
	launch.redactions = slices.Concat(launch.redactions, h.config.redactions)
	launch.redactNames = slices.Concat(launch.redactNames, h.config.redactEnv)
	// `runs resume` reads a relative path from the recorded workspace.
	if path := launch.manifest.GraphPath; !filepath.IsAbs(path) {
		launch.manifest.GraphPath = filepath.Join(launch.manifest.WorkspacePath, path)
	}
}

// strictestMode is the strongest of the recorded mode, that of `serve` and
// every mode the log records.
func strictestMode(log []events.Event, recorded, own graph.PolicyMode) graph.PolicyMode {
	mode := graph.EffectiveMode(recorded, own)
	for _, e := range log {
		if evaluated, ok := e.Payload.(events.PolicyEvaluatedPayload); ok && evaluated.Mode == events.PolicyModeEnforce {
			return graph.PolicyModeEnforce
		}
	}
	return mode
}

// enter accepts only the directory `serve` works in: every run it executes at
// once resolves relative paths from there.
func (h *serveHost) enter(workspace string) (func(), bool) {
	leave := func() {}
	recorded, err := canonpath.Resolve(workspace)
	if err != nil {
		return leave, false
	}
	own, err := canonpath.Resolve(h.dir)
	if err == nil && own == recorded {
		return leave, true
	}
	info, err := os.Stat(recorded)
	h.elsewhere = err == nil && info.IsDir()
	return leave, false
}

// checkStarting applies the ADR-0060 decision 4 checks to the Agent nodes this
// resume starts, and holds the recorded adapters to the ones of `serve`. Check
// 4.1 is one of the start checks of both entries, over the recorded and the
// served names together.
func (h *serveHost) checkStarting(ctx context.Context, starting *graph.Definition, launch restoredLaunch) error {
	checks := agentStartChecks{redacted: launch.redactNames, roots: h.config.registered, adapters: h.config.agents}
	if err := refuseUnregisteredWorkspaces(ctx, starting, checks.roots); err != nil {
		return err
	}
	if err := refuseUnregisteredAdapters(starting, checks.adapters); err != nil {
		return err
	}
	if err := refuseOtherAdapters(starting, checks.adapters, launch.manifest.Adapters); err != nil {
		return err
	}
	return refuseUnavailableAdapters(ctx, starting, checks.adapters)
}

// adapterMismatchCode is the refusal of a resume whose recorded adapter is not
// the one `serve` has under that name.
const adapterMismatchCode = "adapter_mismatch"

// refuseOtherAdapters requires every adapter that starting names to have been
// recorded with the binary and option `serve` was started with.
func refuseOtherAdapters(starting *graph.Definition, own serveAdapters, recorded []store.ManifestAdapter) error {
	byAdapter := nodesByAdapter(starting)
	registered := own.manifest()
	var nodes []string
	var remedies []string
	for _, id := range sortedAdapters(byAdapter) {
		same := func(a store.ManifestAdapter) bool { return a.ID == string(id) }
		was := slices.IndexFunc(recorded, same)
		is := slices.IndexFunc(registered, same)
		if was >= 0 && is >= 0 && recorded[was] == registered[is] {
			continue
		}
		nodes = append(nodes, byAdapter[id]...)
		remedies = append(remedies, "adapter "+string(id)+": serve was not started with the binary and option the run recorded; start serve with those of the run, or use `agentplane runs resume`")
	}
	if len(nodes) == 0 {
		return nil
	}
	return &api.StartError{Status: http.StatusUnprocessableEntity, Code: adapterMismatchCode, Message: strings.Join(remedies, "; "), Nodes: distinctSorted(nodes)}
}
