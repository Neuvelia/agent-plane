package main

import (
	"agentplane/internal/adapter/system"
	"agentplane/internal/adapter/yamlgraph"
	"agentplane/internal/domain/run"
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agentplane/internal/agent"
	"agentplane/internal/app/permissions"
	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
	"agentplane/internal/runtime"
	"agentplane/internal/store"
	"agentplane/internal/version"
)

const (
	exitOK          = 0
	exitInternal    = 1
	exitUsage       = 2
	exitGraph       = 3
	exitRun         = 4
	exitRunTimeout  = 124 // run deadline, GNU timeout convention (F3.4 Q4)
	exitInterrupted = 130
)

func runCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && args[0] == "version" {
		if _, err := fmt.Fprintln(stdout, version.String()); err != nil {
			return presentationError(err, stderr)
		}
		return exitOK
	}
	if code, ok := graphCommand(ctx, args, stdout, stderr); ok {
		return code
	}
	if code, ok := firstWordCommand(ctx, args, stdout, stderr); ok {
		return code
	}
	if len(args) >= 2 && args[0] == "runs" && (args[1] == "list" || args[1] == "show") {
		return runsCommand(ctx, args[1], args[2:], stdout, stderr)
	}
	if len(args) >= 2 && args[0] == "runs" && args[1] == "orphans" {
		return orphansCommand(ctx, args[2:], stdout, stderr)
	}
	if len(args) >= 2 && args[0] == "runs" && args[1] == "prune" {
		return runsPruneCommand(ctx, args[2:], stdout, stderr)
	}
	if len(args) >= 2 && args[0] == "runs" && args[1] == "export" {
		return runsExportCommand(args[2:], stdout, stderr)
	}
	if wantsJSON(args) {
		return usageError("agentplane", errors.New("unknown command"), true, stdout, stderr)
	}
	if _, err := fmt.Fprintln(stderr, "usage: agentplane graph validate PATH [--json] | agentplane graph permissions PATH [--json] | agentplane graph import --from agentctl-v1 SOURCE [--output FILE] [--workdir DIR] [--allow-weaker] [--json] | agentplane run PATH [--input key=value]... [--redact-env NAME]... [--approve NODE]... [--reject NODE]... [--store-dir DIR] [--record-values] [--record-diffs] [--keep-shell-logs] [--resumable] [--policy-mode audit|enforce] [--max-concurrency N] [--worktree-root ABSOLUTE_PATH] [--retain-worktrees never|failed|always] [--adapter codex --codex-bin ABSOLUTE_PATH] [--adapter claude --claude-bin ABSOLUTE_PATH] [--adapter cursor-agent --cursor-agent-bin ABSOLUTE_PATH] [--adapter gemini --gemini-bin ABSOLUTE_PATH] [--adapter grok --grok-bin ABSOLUTE_PATH] [--adapter copilot --copilot-bin ABSOLUTE_PATH] [--adapter opencode --opencode-bin ABSOLUTE_PATH --opencode-model PROVIDER/MODEL] [--watch | --json] | agentplane serve [--store-dir DIR] [--redact-env NAME]... [--record-values] [--record-diffs] [--keep-shell-logs] [--resumable] [--policy-mode audit|enforce] [--max-concurrency N] [--worktree-root ABSOLUTE_PATH] [--retain-worktrees never|failed|always] [--codex-bin ABSOLUTE_PATH] [--claude-bin ABSOLUTE_PATH] [--cursor-agent-bin ABSOLUTE_PATH] [--gemini-bin ABSOLUTE_PATH] [--grok-bin ABSOLUTE_PATH] [--copilot-bin ABSOLUTE_PATH] [--opencode-bin ABSOLUTE_PATH --opencode-model PROVIDER/MODEL] | agentplane adapters [--json] | agentplane runs list [--store-dir DIR] [--json] | agentplane runs show RUN_ID [--store-dir DIR] [--json] | agentplane runs orphans [RUN_ID] [--store-dir DIR] [--json] | agentplane runs orphans RUN_ID --terminate [--cancel-grace D] [--store-dir DIR] [--json] | agentplane runs prune [--store-dir DIR] [--dry-run] [--json] | agentplane runs export RUN_ID --format json|csv [--output FILE] [--store-dir DIR] | agentplane self-check | agentplane version"); err != nil {
		return presentationError(err, stderr)
	}
	return exitUsage
}

// graphCommand runs the `graph` subcommands.
func graphCommand(ctx context.Context, args []string, stdout, stderr io.Writer) (int, bool) {
	if len(args) < 2 || args[0] != "graph" {
		return 0, false
	}
	switch rest := args[2:]; args[1] {
	case "validate":
		return validateCommand(rest, stdout, stderr), true
	case "permissions":
		return permissionsCommand(ctx, rest, stdout, stderr), true
	case "import":
		return graphImportCommand(rest, stdout, stderr), true
	}
	return 0, false
}

// firstWordCommand runs the commands that their first word alone selects.
func firstWordCommand(ctx context.Context, args []string, stdout, stderr io.Writer) (int, bool) {
	if len(args) == 0 {
		return 0, false
	}
	switch rest := args[1:]; args[0] {
	case "run":
		return executeCommand(ctx, rest, stdout, stderr), true
	case "self-check":
		return selfCheckCommand(ctx, rest, stdout, stderr), true
	case "serve":
		return serveCommand(ctx, rest, stdout, stderr), true
	case "adapters":
		return adaptersCommand(rest, stdout, stderr), true
	}
	return 0, false
}

func commandFlags(name string, args []string) (string, *flag.FlagSet, error) {
	if len(args) == 0 || args[0] == "" || args[0][0] == '-' {
		return "", nil, fmt.Errorf("%s requires a graph file path first", name)
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return args[0], fs, nil
}

func readDefinition(path string) (*graph.Definition, error) {
	def, _, err := readDefinitionBytes(path)
	return def, err
}

// readDefinitionBytes also returns the exact bytes that were parsed so a run
// store can snapshot the definition that actually executed.
func readDefinitionBytes(path string) (*graph.Definition, []byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("read graph file %q: %w", path, err)
	}
	def, err := yamlgraph.Parse(data)
	if err != nil {
		return nil, nil, fmt.Errorf("parse graph file %q: %w", path, err)
	}
	return def, data, nil
}

func validateCommand(args []string, stdout, stderr io.Writer) int {
	path, fs, err := commandFlags("graph validate", args)
	if err != nil {
		return usageError("graph validate", err, wantsJSON(args), stdout, stderr)
	}
	jsonMode := fs.Bool("json", false, "emit one JSON document")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return usageError("graph validate", err, wantsJSON(args), stdout, stderr)
	}
	def, err := readDefinition(path)
	if err != nil {
		return commandError("graph validate", "error", "graph", err, nil, *jsonMode, stdout, stderr, exitGraph)
	}
	validation := validateGraph(def)
	status, code := "valid", exitOK
	if validation.HasErrors() {
		status, code = "invalid", exitGraph
	}
	if *jsonMode {
		return writeJSON(stdout, stderr, cliDocument{Command: "graph validate", Status: status, GraphID: shownGraphID(def.ID), Diagnostics: nonNilDiagnostics(validation.Diagnostics)}, code)
	}
	if err := renderDiagnostics(stderr, validation.Diagnostics); err != nil {
		return presentationError(err, stderr)
	}
	if _, err := fmt.Fprintf(stderr, "Graph %s: %s\n", graphIDText(def.ID), status); err != nil {
		return presentationError(err, stderr)
	}
	return code
}

func executeCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	path, fs, err := commandFlags("run", args)
	if err != nil {
		return usageError("run", err, wantsJSON(args), stdout, stderr)
	}
	jsonMode := fs.Bool("json", false, "emit one JSON document")
	var adapterChoice adapterFlags
	adapters := adaptersWithin(configBoundary(ctx))
	adapterChoice.register(fs, adapters)
	watch := fs.Bool("watch", false, "show events as they occur")
	concurrency := fs.Int("max-concurrency", 2, "maximum concurrent nodes")
	grace := cancelGraceFlag(fs)
	runTimeout := runTimeoutFlagOn(fs)
	var inputs inputFlags
	var redactEnv inputFlags
	var approveNodes, rejectNodes inputFlags
	storeDir := fs.String("store-dir", "", "persist the run under this directory (events.jsonl + graph.yaml)")
	recordValues := fs.Bool("record-values", false, "record bounded, redacted graph input and accepted output values as events")
	recordDiffs := fs.Bool("record-diffs", false, "record bounded, redacted per-attempt file diffs of Agent loop nodes as events")
	keepShellLogs := fs.Bool("keep-shell-logs", false, "keep the complete, redacted stdout and stderr of Shell nodes as artifacts in the run store (requires --store-dir)")
	resumable := fs.Bool("resumable", false, "store what a later resume needs: complete, unredacted graph input and accepted output values and the launch settings (requires --store-dir)")
	policyModeText := policyModeFlag(fs)
	var isolation isolationFlags
	isolation.register(fs)
	fs.Var(&approveNodes, "approve", "approve a human node by ID; repeatable")
	fs.Var(&rejectNodes, "reject", "reject a human node by ID; repeatable")
	fs.Var(&inputs, "input", "graph input as key=value; repeat for multiple inputs")
	fs.Var(&redactEnv, "redact-env", "redact a named environment value from event logs and run results")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return usageError("run", err, wantsJSON(args), stdout, stderr)
	}
	// Nodes, the watch renderer and the store warn while the run executes.
	stderr = &lockedWriter{w: stderr}
	if err := adapterChoice.validate(); err != nil {
		return usageError("run", err, *jsonMode, stdout, stderr)
	}
	if *jsonMode && *watch {
		return usageError("run", errors.New("--json and --watch cannot be combined"), true, stdout, stderr)
	}
	if *concurrency < 1 {
		return usageError("run", errors.New("--max-concurrency must be at least 1"), *jsonMode, stdout, stderr)
	}
	if *keepShellLogs && *storeDir == "" {
		return usageError("run", errKeepShellLogsWithoutStore, *jsonMode, stdout, stderr)
	}
	if *resumable && *storeDir == "" {
		return usageError("run", errResumableWithoutStore, *jsonMode, stdout, stderr)
	}
	policyMode, err := parsePolicyMode(*policyModeText)
	if err != nil {
		return usageError("run", err, *jsonMode, stdout, stderr)
	}
	term, err := parseRunTermination(*grace, runTimeout, escalation(ctx))
	if err != nil {
		return usageError("run", err, *jsonMode, stdout, stderr)
	}
	// Rows are identical except the policy; flags registered on the first table stay valid.
	adapters = adaptersFor(configBoundary(ctx), term.policy())
	adapterChoice.table = adapters
	if _, err := isolation.policy(); err != nil {
		return usageError("run", err, *jsonMode, stdout, stderr)
	}
	if err := validateInputSyntax(inputs); err != nil {
		return usageError("run", err, *jsonMode, stdout, stderr)
	}
	redactions, err := redactionsFromEnv(redactEnv)
	if err != nil {
		return usageError("run", err, *jsonMode, stdout, stderr)
	}
	def, graphBytes, err := readDefinitionBytes(path)
	if err != nil {
		return commandError("run", "error", "graph", err, nil, *jsonMode, stdout, stderr, exitGraph)
	}
	validation := validateForRun(def)
	if validation.HasErrors() {
		return commandError("run", "invalid", "validation", nil, validation.Diagnostics, *jsonMode, stdout, stderr, exitGraph)
	}
	if len(adapterChoice.ids) > 0 {
		if err := requireRedactedAgentEnvironment(def, redactEnv, os.LookupEnv); err != nil {
			return usageError("run", err, *jsonMode, stdout, stderr)
		}
	}
	values, valueValidation, err := parseInputs(def, inputs)
	if err != nil {
		return usageError("run", err, *jsonMode, stdout, stderr)
	}
	plan, compiled := graph.CompileBindings(def)
	if !compiled.Valid() {
		return commandError("run", "invalid", "validation", nil, compiled.Diagnostics, *jsonMode, stdout, stderr, exitGraph)
	}
	inputValidation := plan.ValidateGraphInputs(values)
	allDiagnostics := append(append([]graph.Diagnostic(nil), validation.Diagnostics...), valueValidation.Diagnostics...)
	allDiagnostics = append(allDiagnostics, inputValidation.Diagnostics...)
	if valueValidation.HasErrors() || inputValidation.HasErrors() {
		return commandError("run", "invalid", "input", nil, allDiagnostics, *jsonMode, stdout, stderr, exitGraph)
	}
	if !*jsonMode {
		if err := renderDiagnostics(stderr, validation.Diagnostics); err != nil {
			return presentationError(err, stderr)
		}
	}
	decisions, err := decisionProvider(def, approveNodes, rejectNodes, stdinInteractive(), os.Stdin, stderr)
	if err != nil {
		return usageError("run", err, *jsonMode, stdout, stderr)
	}
	opts := runtime.Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}, MaxConcurrency: *concurrency, LogRedactions: redactions, Decisions: decisions, RecordValues: *recordValues, SecretResolver: secretResolver(), RunMetadata: runMetadataFor(path), TimeLimits: term.limits()}
	configureSecretScan(&opts)
	opts.StoredMaterial = storedMaterial{graphBytes: graphBytes, def: def, flags: inputs, values: values}
	// The report is the last preflight step: text goes to stderr before any
	// event is shown; --json carries it in the run document instead.
	var shownReport *permissions.Report
	opts.Policy = runPolicy(policyMode, reportTo(stderr))
	if *jsonMode {
		opts.Policy.Report = func(report permissions.Report) error { shownReport = &report; return nil }
	}
	if err := isolation.configure(def, &opts); err != nil {
		return usageError("run", err, *jsonMode, stdout, stderr)
	}
	configureAttemptDiffs(*recordDiffs, def, &opts)
	announceRecordDiffs(*recordDiffs, stderr)
	announceKeepShellLogs(*keepShellLogs, stderr)
	announceResumable(*resumable, stderr)
	var writer persister
	if *storeDir != "" {
		runStore := store.Store{Dir: *storeDir}
		if err := runStore.Check(); err != nil {
			return commandError("run", "error", "internal", err, nil, *jsonMode, stdout, stderr, exitInternal)
		}
		if graphHoldsSecret(def, graphBytes, redactions) {
			return commandError("run", "error", "graph", errGraphHoldsSecret, nil, *jsonMode, stdout, stderr, exitGraph)
		}
		if *resumable {
			manifest, err := launchSettings{graphPath: path, redactEnv: redactEnv, term: term, adapters: adapterChoice.manifest(), isolation: isolation, recordValues: *recordValues, recordDiffs: *recordDiffs, keepShellLogs: *keepShellLogs, policyMode: policyMode}.manifest()
			if err != nil {
				return commandError("run", "error", "internal", err, nil, *jsonMode, stdout, stderr, exitInternal)
			}
			writer = openResumable(runStore, resumableRun{graph: graphBytes, manifest: manifest, inputs: values}, &opts, stderr)
		} else {
			writer = openPersister(runStore, graphBytes)
		}
		opts.Persist = writer.Append
		if *keepShellLogs {
			opts.ShellLogs = newShellLogStore(runStore, stderr)
		}
	}
	runCtx := ctx
	var finishWatch func([]events.Event) error
	if *watch {
		watchCtx, cancelWatch := context.WithCancel(ctx)
		defer cancelWatch()
		runCtx = watchCtx
		live := make(chan events.Event)
		opts.LiveEvents = live
		replay := make(chan []events.Event, 1)
		done := make(chan error, 1)
		go func() {
			renderer := newEventRenderer(stdout, stderr, true)
			done <- renderWatchEvents(renderer, live, replay, cancelWatch)
		}()
		finishWatch = func(retained []events.Event) error {
			close(live)
			replay <- retained
			return awaitWatchOutput(ctx, done, watchOutputGrace)
		}
	}
	record := recordProcesses(writer, stderr)
	record.isolation(opts.Workspaces)
	executor := selectExecutor(def, adapters.cliRemedy, term.policy(), record)
	if adapters := adapterChoice.adapters(); adapters != nil {
		executor = nodeExecutor{agents: agent.Executor{Adapters: adapters, Remedy: adapterChoice.remedy}, policy: term.policy(), record: record}
	}
	result, err := runtime.Run(runCtx, def, values, executor, opts)
	if writer != nil {
		if closeErr := writer.Close(); closeErr != nil && result.PersistError == nil {
			result.PersistError = closeErr
		}
	}
	// A persistence failure never hides what the run did: the result is still
	// shown, and the command exits 1 with the run ID and the partial log path.
	var persistFailure error
	if err == nil && result.PersistError != nil {
		persistFailure = fmt.Errorf("run %s was not persisted (a partial log may exist under %s): %w", result.RunID, filepath.Join(*storeDir, string(result.RunID)), result.PersistError)
	}
	if finishWatch != nil {
		if writeErr := finishWatch(result.Events); writeErr != nil {
			return presentationError(writeErr, stderr)
		}
	}
	if err != nil {
		var preflight *run.PreflightError
		if errors.As(err, &preflight) {
			return commandError("run", "invalid", "input", nil, preflight.Diagnostics.Diagnostics, *jsonMode, stdout, stderr, exitGraph)
		}
		return commandError("run", "error", "internal", err, nil, *jsonMode, stdout, stderr, exitInternal)
	}
	code := exitRun
	if result.State == run.RunSucceeded {
		code = exitOK
	}
	if result.State == run.RunCancelled {
		code = exitInterrupted
		if result.Reason == run.CancelRunTimeout {
			code = exitRunTimeout
		}
	}
	if persistFailure != nil {
		code = exitInternal
	}
	if *jsonMode {
		doc := documentForRun(result, allDiagnostics)
		doc.Permissions = shownReport
		if persistFailure != nil {
			doc.Error = &cliError{Kind: "internal", Message: persistFailure.Error()}
		}
		return writeJSON(stdout, stderr, doc, code)
	}
	if !*watch {
		renderer := newEventRenderer(stdout, stderr, false)
		for _, event := range result.Events {
			if err := renderer.Event(event); err != nil {
				return presentationError(err, stderr)
			}
		}
	}
	if result.Failure != nil {
		if err := renderFailure(stderr, result.Failure); err != nil {
			return presentationError(err, stderr)
		}
	}
	if persistFailure != nil {
		if _, err := fmt.Fprintln(stderr, persistFailure); err != nil {
			return presentationError(err, stderr)
		}
	}
	if err := renderIsolation(stderr, result.Isolation); err != nil {
		return presentationError(err, stderr)
	}
	return code
}

// persister is the run store's write side, a seam so a mid-run write failure
// can be exercised without relying on filesystem permissions.
type persister interface {
	Append(events.Event) error
	Close() error
}

var openPersister = func(s store.Store, graph []byte) persister { return s.NewWriter(graph) }

var errGraphHoldsSecret = errors.New("graph file contains the value of a configured --redact-env secret; remove it from the graph before storing the run")

// graphHoldsSecret guards the store's byte copy of the graph: a secret embedded
// in the graph would be duplicated into the store. Graphs must reference
// secrets, never contain them (AGENTS.md). `run --store-dir` and `serve` share it.
func graphHoldsSecret(def *graph.Definition, graphBytes []byte, redactions []string) bool {
	for _, secret := range redactions {
		if secret != "" && (bytes.Contains(graphBytes, []byte(secret)) || definitionHoldsSecret(def, secret)) {
			return true
		}
	}
	return false
}

// definitionHoldsSecret reports whether any string in the parsed definition -
// values, map keys such as node and port IDs, edge references, bindings - holds
// the secret. It walks the whole structure by reflection so no field can be
// forgotten, and it compares parsed values, so YAML escapes, folding and unicode
// escapes cannot hide a secret from the byte-level check on the stored snapshot.
func definitionHoldsSecret(def *graph.Definition, secret string) bool {
	return definitionHolds(def, func(text string) bool { return strings.Contains(text, secret) })
}

func wantsJSON(args []string) bool {
	for _, arg := range args {
		if arg == "--json" || arg == "-json" || arg == "--json=true" {
			return true
		}
	}
	return false
}

func usageError(command string, err error, jsonMode bool, stdout, stderr io.Writer) int {
	if err == nil {
		err = errors.New("unexpected positional argument")
	}
	if jsonMode {
		return commandError(command, "error", "usage", err, nil, true, stdout, stderr, exitUsage)
	}
	if err != nil {
		if _, writeErr := fmt.Fprintf(stderr, "%s: %v\n", command, err); writeErr != nil {
			return presentationError(writeErr, stderr)
		}
	}
	return exitUsage
}

func commandError(command, status, kind string, err error, diagnostics []graph.Diagnostic, jsonMode bool, stdout, stderr io.Writer, code int) int {
	if jsonMode {
		doc := cliDocument{Command: command, Status: status, Diagnostics: nonNilDiagnostics(diagnostics)}
		if err != nil {
			doc.Error = &cliError{Kind: kind, Message: err.Error()}
		}
		return writeJSON(stdout, stderr, doc, code)
	}
	if err != nil {
		if _, writeErr := fmt.Fprintln(stderr, err); writeErr != nil {
			return presentationError(writeErr, stderr)
		}
	}
	if writeErr := renderDiagnostics(stderr, diagnostics); writeErr != nil {
		return presentationError(writeErr, stderr)
	}
	return code
}

func presentationError(err error, stderr io.Writer) int {
	_, _ = fmt.Fprintf(stderr, "write human output: %v\n", err)
	return exitInternal
}

const watchOutputGrace = 100 * time.Millisecond

// awaitWatchOutput waits for the renderer to drain. Cancellation at any point,
// including after the run finished, bounds the wait so an unresponsive terminal
// cannot keep the command alive.
func awaitWatchOutput(ctx context.Context, done <-chan error, grace time.Duration) error {
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	select {
	case err := <-done:
		return err
	case <-time.After(grace):
		return nil
	}
}
