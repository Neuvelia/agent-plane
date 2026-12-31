package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"io"
	"net"
	"net/http"
	"os"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/api"
	"github.com/Neuvelia/tarmind/internal/capability"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/gitstate"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/version"
)

// serveStdin is replaced in tests. The server exits when it is closed, which is
// how a desktop shell that spawned it takes it down with itself. A terminal that
// ended is first given the time of its hangup signal (hangupwait.go).
var serveStdin io.Reader = os.Stdin

// awaitInputEnd returns once stdin has ended. Only a terminal is then given the
// time of its hangup signal: the end of a pipe stops the server at once.
func awaitInputEnd(ctx context.Context, stdin io.Reader, wait hangupWait) {
	_, _ = io.Copy(io.Discard, stdin)
	if wait.onTerminal() {
		wait.cancelled(ctx)
	}
}

// serveCommand starts the loopback API (ADR-0019). It prints exactly one JSON
// line {"port":N,"token":"..."} on stdout for the parent process and nothing
// else there; the token is never logged or placed in a URL.
func serveCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("serve")
	dir := fs.String("store-dir", defaultStoreDir, "run store `DIR`")
	concurrency := fs.Int("max-concurrency", 2, "run at most `N` nodes of a run at once")
	recordValues := fs.Bool("record-values", false, "record bounded, redacted graph input and accepted output values as events")
	recordDiffs := fs.Bool("record-diffs", false, "record bounded, redacted per-attempt file diffs of Agent loop nodes as events")
	keepShellLogs := fs.Bool("keep-shell-logs", false, "keep the complete, redacted stdout and stderr of Shell nodes as artifacts in the run store")
	keepCheckOutput := fs.Bool("keep-check-output", false, "keep the complete, redacted stdout and stderr of test_command checks as artifacts in the run store")
	resumable := fs.Bool("resumable", false, "store what a later resume needs: complete, unredacted graph input and accepted output values and the launch settings")
	policyModeText := policyModeFlag(fs)
	var redactEnv inputFlags
	fs.Var(&redactEnv, "redact-env", "redact the value of the environment variable `NAME` from events and run results; repeatable")
	var isolation isolationFlags
	isolation.register(fs)
	grace := cancelGraceFlag(fs)
	adapters := installedAdapters()
	serveAgents := registerServeAdapterFlags(fs, adapters)
	if err := parseFlags(fs, args); err != nil || fs.NArg() != 0 {
		return usageError("serve", err, false, stdout, stderr)
	}
	term, err := parseTermination(*grace, escalation(ctx))
	if err != nil {
		return usageError("serve", err, false, stdout, stderr)
	}
	// Rows are identical except the policy; flags registered on the first table stay valid.
	adapters = adaptersFor("", term.policy())
	serveAgents.table = adapters
	if err := serveAgents.validate(); err != nil {
		return usageError("serve", err, false, stdout, stderr)
	}
	serveAgents.build()
	if *concurrency < 1 {
		return usageError("serve", errors.New("--max-concurrency must be at least 1"), false, stdout, stderr)
	}
	policyMode, err := parsePolicyMode(*policyModeText)
	if err != nil {
		return usageError("serve", err, false, stdout, stderr)
	}
	if _, err := isolation.policy(); err != nil {
		return usageError("serve", err, false, stdout, stderr)
	}
	// An unset variable refuses to start: recording must never run with a
	// redaction list that silently lost an entry (ADR-0023).
	redactions, err := redactionsFromEnv(redactEnv)
	if err != nil {
		return usageError("serve", err, false, stdout, stderr)
	}
	// Runs, retention and the start-up report write to stderr concurrently.
	stderr = &lockedWriter{w: stderr}
	announceRecordDiffs(*recordDiffs, stderr)
	announceKeepShellLogs(*keepShellLogs, stderr)
	announceKeepCheckOutput(*keepCheckOutput, stderr)
	announceResumable(*resumable, stderr)
	runStore := store.Store{Dir: *dir}
	if err := runStore.Check(); err != nil {
		return commandError("serve", "error", "internal", err, nil, false, stdout, stderr, exitInternal)
	}
	token, err := api.NewToken()
	if err != nil {
		return commandError("serve", "error", "internal", err, nil, false, stdout, stderr, exitInternal)
	}
	listener, err := api.Listen()
	if err != nil {
		return commandError("serve", "error", "internal", err, nil, false, stdout, stderr, exitInternal)
	}
	defer listener.Close()
	// Every way the server stops cancels its runs with the typed cause
	// "interrupt" (ADR-0028), never a bare cancel, so their terminal reasons are
	// typed. A signal already carries it through ctx.
	serveCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stdin := serveStdin // read once, before the announcement a parent waits for
	wait := newHangupWait(stdin)
	go func() {
		awaitInputEnd(serveCtx, stdin, wait)
		cancel(run.CancelCause{Reason: run.CancelInterrupt})
	}()
	checks := newGitChecks() // shared by every request; runs do not use it
	server := &api.Server{
		Token: token, Store: runStore, Hub: api.NewHub(),
		MaxConcurrency:     *concurrency,
		Validate:           validateForAPI,
		ValidateDefinition: diagnosticsFor,
		NodeTypes:          nodeCatalogue(),
		DrainBound:         term.drainBound(),
		Capabilities:       &capability.Service{Detect: serveCapabilityDetector(serveAgents.bins, adapters, *concurrency).Detect},
		ValidateRepository: gitstate.CanonicalWorkspace,
		WorkspaceCount:     checks.limitCount(countWorkspace),
		Permissions:        permissionsPreview(policyMode, checks),
		Export:             exporter(runStore),
		Escalate:           term.escalate,
	}
	// Start is set after the literal because it captures server.RegisteredRepositories.
	config := serveRunOptions{term: term, concurrency: *concurrency, redactions: redactions, recordValues: *recordValues, recordDiffs: *recordDiffs, keepShellLogs: artifactWarnings(*keepShellLogs, stderr), keepCheckOutput: artifactWarnings(*keepCheckOutput, stderr), resumable: resumableWarnings(*resumable, stderr), isolation: isolation, agents: *serveAgents, redactEnv: redactEnv, registered: server.RegisteredRepositories, server: server, policyMode: policyMode, warnings: stderr}
	server.Start, server.Resume = starter(runStore, config), resumer(runStore, config)
	server.Resumability = resumability(runStore)
	if onServe != nil {
		onServe(server)
	}
	tcp, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		return commandError("serve", "error", "internal", errors.New("listener is not TCP"), nil, false, stdout, stderr, exitInternal)
	}
	line, err := json.Marshal(map[string]any{"port": tcp.Port, "token": token})
	if err != nil {
		return commandError("serve", "error", "internal", err, nil, false, stdout, stderr, exitInternal)
	}
	if _, err := fmt.Fprintf(stdout, "%s\n", line); err != nil {
		return presentationError(err, stderr)
	}
	// Retention runs after the announcement the desktop waits for, so a large
	// store never delays startup. The goroutine ends with serveCtx and is awaited.
	pruned := make(chan error, 1)
	go func() {
		err := pruneOnServeStart(serveCtx, runStore, stderr)
		reportOrphansOnServeStart(serveCtx, newProcessReporter(runStore), stderr)
		if onRetentionApplied != nil {
			onRetentionApplied()
		}
		pruned <- err
	}()
	serveErr := server.Serve(serveCtx, listener)
	cancel(run.CancelCause{Reason: run.CancelInterrupt})
	pruneErr := <-pruned
	if serveErr != nil {
		return commandError("serve", "error", "internal", serveErr, nil, false, stdout, stderr, exitInternal)
	}
	if pruneErr != nil {
		return presentationError(pruneErr, stderr)
	}
	return exitOK
}

func validateForAPI(path string) (string, []graph.Diagnostic, error) {
	def, err := readDefinition(path)
	if err != nil {
		return "", nil, err
	}
	validation := validateGraph(def)
	status := "valid"
	if validation.HasErrors() {
		status = "invalid"
	}
	return status, validation.Diagnostics, nil
}

// starter composes the same validation and execution as `tarmind run`, and
// persists every event to the run store before the hub (and so any client) can
// see it.
// serveRunOptions is the per-server run configuration fixed at startup.
type serveRunOptions struct {
	// term is the --cancel-grace and second-interrupt channel every run's
	// process trees are stopped by.
	term         termination
	concurrency  int
	redactions   []string
	recordValues bool
	recordDiffs  bool
	// keepShellLogs receives the warnings of lost Shell logs; nil means
	// --keep-shell-logs is off (F3.5, ADR-0074).
	keepShellLogs io.Writer
	// keepCheckOutput is the same for --keep-check-output (F3.5a, ADR-0099).
	keepCheckOutput io.Writer
	// resumable receives the warnings of values that could not be stored; nil
	// means --resumable is off (F3.3, ADR-0070).
	resumable io.Writer
	isolation isolationFlags
	// agents is the adapter set serve was started with (ADR-0060): it runs the
	// Agent nodes and supplies the Agent remedies.
	agents serveAdapters
	// redactEnv is the --redact-env name set that ADR-0058 check 4.1 reads.
	redactEnv inputFlags
	// registered reads the sidecar's registered repository set (ADR-0063); nil
	// means an empty set, so every Agent graph is refused.
	registered registeredRoots
	// server owns the processes a run start leaves to it; nil owns none.
	server *api.Server
	// policyMode is --policy-mode, the runner's mode for every run this
	// sidecar starts; a graph can raise it, never lower it (owner decision N3
	// of #376). Served runs show no report: the desktop view is F3.9c.
	policyMode graph.PolicyMode
	// warnings is the server's stderr, safe for concurrent runs; nil discards.
	warnings io.Writer
	// jobs makes the jobs of the worktrees of one served run.
	jobs jobsSource
}

// runConcurrency is the bound one served run uses: the lower per-run value
// POST /runs checked against --max-concurrency, or the flag itself (ADR-0064).
func (config serveRunOptions) runConcurrency(request api.StartRequest) int {
	if request.MaxConcurrency > 0 {
		return request.MaxConcurrency
	}
	return config.concurrency
}

func starter(runStore store.Store, config serveRunOptions) api.StartFunc {
	return func(ctx context.Context, request api.StartRequest, persist func(events.Event) error, decisions runtime.DecisionProvider) error {
		graphPath, inputs := request.GraphPath, request.Inputs
		def, graphBytes, err := readReviewedDefinition(graphPath, request.GraphVersion)
		if err != nil {
			return err
		}
		if graphHoldsSecret(def, graphBytes, config.redactions) {
			return &api.StartError{Status: http.StatusUnprocessableEntity, Message: errGraphHoldsSecret.Error()}
		}
		validation := validateForRun(def)
		if validation.HasErrors() {
			return &api.StartError{Status: http.StatusUnprocessableEntity, Message: "graph is invalid", Diagnostics: validation.Diagnostics}
		}
		if err := validateInputSyntax(inputs); err != nil {
			return &api.StartError{Status: http.StatusBadRequest, Message: err.Error()}
		}
		values, valueValidation, err := parseInputs(def, inputs)
		if err != nil {
			return &api.StartError{Status: http.StatusBadRequest, Message: err.Error()}
		}
		plan, compiled := graph.CompileBindings(def)
		if !compiled.Valid() {
			return &api.StartError{Status: http.StatusUnprocessableEntity, Message: "graph bindings are invalid", Diagnostics: compiled.Diagnostics}
		}
		inputValidation := plan.ValidateGraphInputs(values)
		if valueValidation.HasErrors() || inputValidation.HasErrors() {
			all := append(append([]graph.Diagnostic{}, valueValidation.Diagnostics...), inputValidation.Diagnostics...)
			return &api.StartError{Status: http.StatusUnprocessableEntity, Message: "graph inputs are invalid", Diagnostics: all}
		}
		if conflict := findStoreConflict(runStore.Dir, def); config.resumable != nil && conflict != nil {
			return &api.StartError{Status: http.StatusUnprocessableEntity, Code: storeInWorkspaceCode, Message: conflict.message(), Nodes: conflict.nodes}
		}
		// ADR-0060 decision 4: the Agent checks 4.1 to 4.4 run here, in order,
		// before the store writer exists.
		checks := agentStartChecks{redacted: config.redactEnv, roots: config.registered, adapters: config.agents}
		if err := config.server.OwnChecks(ctx, func(owned context.Context) error { return beginAgentStart(owned, def, checks) }); err != nil {
			return err
		}
		writer := openPersister(runStore, graphBytes)
		runCtx, stop := context.WithCancel(ctx)
		defer stop()
		// The store write comes first and a client sees an event only after it is
		// durable. If the write fails the run is stopped and nothing further is
		// forwarded, so the UI never shows what is not on disk (ADR-0019).
		sink := func(e events.Event) error {
			if werr := writer.Append(e); werr != nil {
				stop()
				return werr
			}
			return persist(e)
		}
		opts := runtime.Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}, MaxConcurrency: config.runConcurrency(request), LogRedactions: config.redactions, RecordValues: config.recordValues, Decisions: decisions, Persist: sink, SecretResolver: secretResolver(), TimeLimits: config.term.limits(), CancelHandle: request.Cancel}
		opts.RunMetadata = config.server.OwnMetadata(runMetadataFor(graphPath))
		opts.OwnPreflight = config.server.OwnWork
		if config.resumable != nil {
			manifest, err := config.launchSettings(graphPath).manifest()
			if err != nil {
				return err
			}
			// sink reads writer when the first event arrives, so it gets this one.
			writer = openResumable(runStore, resumableRun{graph: graphBytes, manifest: manifest, inputs: values}, &opts, config.resumable)
		}
		configureSecretScan(&opts)
		opts.StoredMaterial = storedMaterial{graphBytes: graphBytes, def: def, flags: inputs, values: values}
		// Served runs evaluate a policy like `run` does, in the --policy-mode
		// mode, and show no report (the desktop reads it from
		// POST /graphs/permissions). A preflight
		// failure is the 422 StartError below, before any store entry exists.
		opts.Policy = runPolicy(config.policyMode, nil)
		opts.PreflightWarnings = serveWarnings(config.warnings)
		if err := config.isolation.configure(def, &opts); err != nil {
			return &api.StartError{Status: http.StatusUnprocessableEntity, Message: err.Error()}
		}
		configureAttemptDiffs(config.recordDiffs, def, &opts)
		configureArtifacts(&opts, runStore, config.keepShellLogs, config.keepCheckOutput)
		// Before the first event: sink reads writer then.
		record := recordProcesses(writer, config.warnings)
		record = record.isolation(opts.Workspaces, config.jobs)
		result, err := runtime.Run(runCtx, def, values, serveExecutor(def, config.agents, config.term.policy(), record), opts)
		if closeErr := writer.Close(); closeErr != nil && result.PersistError == nil {
			result.PersistError = closeErr
		}
		if err != nil {
			var preflight *run.PreflightError
			if errors.As(err, &preflight) {
				return &api.StartError{Status: http.StatusUnprocessableEntity, Message: "preflight failed", Diagnostics: preflight.Diagnostics.Diagnostics}
			}
			return err
		}
		if result.PersistError != nil {
			return &api.StorageError{Err: result.PersistError}
		}
		return nil
	}
}

// capabilityDetector composes F2.11 detection: Git at the engine's fixed path
// and each adapter's own Detect, which runs only when a binary was given, then
// the agent CLIs without an adapter, looked up on PATH without running them. An
// agent with a configured binary is reported by its adapter, so capability
// removes its duplicate agent CLI row. The same flags also register the adapter
// for execution (ADR-0060), which this detector does not depend on.
func capabilityDetector(bins adapterBins, table adapterTable) capability.Detector {
	return capability.Detector{EngineVersion: version.String(), Agents: table.capabilityAgents(bins), CLIs: capability.AgentCLIs, CheckConfinement: confinedChecksProbe}
}

// serveCapabilityDetector is the detector `serve` uses: the composition above
// plus the engine's per-run concurrency, which equals --max-concurrency
// (ADR-0064). Other callers have no such flag and report none.
func serveCapabilityDetector(bins adapterBins, table adapterTable, maxConcurrency int) capability.Detector {
	d := capabilityDetector(bins, table)
	d.MaxConcurrency = maxConcurrency
	return d
}

// onServe lets tests reach the running server (for example its Hub) without
// polling HTTP; it is nil in production.
var onServe func(*api.Server)

// onRetentionApplied lets tests wait for the start-up background step (retention,
// then the process record check), which runs
// in the background and is cancelled by a shutdown, without sleeping.
var onRetentionApplied func()

// serveExecutor mirrors `run`: shell, gate and human graphs are served, and an
// agent node runs with the adapters serve registered at start (ADR-0060). An
// adapter serve was not started with fails with its serve remedy.
func serveExecutor(def *graph.Definition, agents serveAdapters, policy proctree.Policy, record processRecorders) runtime.Executor {
	return selectAgentExecutor(def, agent.Executor{Adapters: agents.built, Remedy: agents.remedy}, policy, record)
}
