package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/store"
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
	fs := newFlagSet("graph validate")
	jsonMode := fs.Bool("json", false, "emit one JSON document")
	path, err := parseOperand(fs, args, "graph validate requires a graph file path first")
	if err != nil || fs.NArg() != 0 {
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
	fs := newFlagSet("run")
	jsonMode := fs.Bool("json", false, "emit one JSON document")
	var adapterChoice adapterFlags
	adapters := adaptersWithin(configBoundary(ctx))
	adapterChoice.register(fs, adapters)
	watch := fs.Bool("watch", false, "show events as they occur")
	concurrency := fs.Int("max-concurrency", 2, "run at most `N` nodes at once")
	grace := cancelGraceFlag(fs)
	runTimeout := runTimeoutFlagOn(fs)
	var inputs inputFlags
	var redactEnv inputFlags
	var approveNodes, rejectNodes inputFlags
	storeDir := fs.String("store-dir", "", "persist the run under `DIR` (events.jsonl + graph.yaml)")
	recordValues := fs.Bool("record-values", false, "record bounded, redacted graph input and accepted output values as events")
	recordDiffs := fs.Bool("record-diffs", false, "record bounded, redacted per-attempt file diffs of Agent loop nodes as events")
	keepShellLogs := fs.Bool("keep-shell-logs", false, "keep the complete, redacted stdout and stderr of Shell nodes as artifacts in the run store (requires --store-dir)")
	keepCheckOutput := fs.Bool("keep-check-output", false, "keep the complete, redacted stdout and stderr of test_command checks as artifacts in the run store (requires --store-dir)")
	resumable := fs.Bool("resumable", false, "store what a later resume needs: complete, unredacted graph input and accepted output values and the launch settings (requires --store-dir)")
	policyModeText := policyModeFlag(fs)
	var isolation isolationFlags
	isolation.register(fs)
	fs.Var(&approveNodes, "approve", "approve the human node `NODE`; repeatable")
	fs.Var(&rejectNodes, "reject", "reject the human node `NODE`; repeatable")
	fs.Var(&inputs, "input", "graph input as `key=value`; repeat for multiple inputs")
	fs.Var(&redactEnv, "redact-env", "redact the value of the environment variable `NAME` from event logs and run results; repeatable")
	path, err := parseOperand(fs, args, "run requires a graph file path first")
	if err != nil || fs.NArg() != 0 {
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
	if *keepCheckOutput && *storeDir == "" {
		return usageError("run", errKeepCheckOutputWithoutStore, *jsonMode, stdout, stderr)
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
	if conflict := findStoreConflict(*storeDir, def); *resumable && conflict != nil {
		problem := &cliError{Kind: "usage", Code: storeInWorkspaceCode, Message: conflict.message(), Nodes: conflict.nodes}
		return runOutput{command: "run", jsonMode: *jsonMode, stdout: stdout, stderr: stderr}.fail(runFailure{exit: exitUsage, status: "error", problem: problem})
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
	out := runOutput{command: "run", jsonMode: *jsonMode, watch: *watch, stdout: stdout, stderr: stderr}
	composition := runComposition{graphPath: path, def: def, material: storedMaterial{graphBytes: graphBytes, def: def, flags: inputs, values: values}, redactions: redactions, term: term, concurrency: *concurrency, decisions: decisions, policyMode: policyMode, isolation: isolation, recordValues: *recordValues, recordDiffs: *recordDiffs, keepShellLogs: *keepShellLogs, keepCheckOutput: *keepCheckOutput, resumable: *resumable}
	opts, shown, err := composition.options(out)
	if err != nil {
		return usageError("run", err, *jsonMode, stdout, stderr)
	}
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
			manifest, err := launchSettings{graphPath: path, redactEnv: redactEnv, term: term, adapters: adapterChoice.manifest(), isolation: isolation, recordValues: *recordValues, recordDiffs: *recordDiffs, keepShellLogs: *keepShellLogs, keepCheckOutput: *keepCheckOutput, policyMode: policyMode}.manifest()
			if err != nil {
				return commandError("run", "error", "internal", err, nil, *jsonMode, stdout, stderr, exitInternal)
			}
			writer = openResumable(runStore, resumableRun{graph: graphBytes, manifest: manifest, inputs: values}, &opts, stderr)
		} else {
			writer = openPersister(runStore, graphBytes)
		}
		opts.Persist = writer.Append
		configureArtifacts(&opts, runStore, artifactWarnings(*keepShellLogs, stderr), artifactWarnings(*keepCheckOutput, stderr))
	}
	return out.execute(ctx, runJob{
		options: opts, shown: shown, writer: writer, storeDir: *storeDir, diagnostics: allDiagnostics,
		executor: func(record processRecorders) runtime.Executor {
			return composeExecutor(def, &adapterChoice, term.policy(), record)
		},
		start: func(ctx context.Context, executor runtime.Executor, opts runtime.Options) (run.Result, error) {
			result, err := runtime.Run(ctx, def, values, executor, opts)
			if err != nil && *resumable && run.IsHangup(context.Cause(ctx)) {
				return result, &interruptedError{err: ctx.Err()} // nothing was stored
			}
			return result, err
		},
	})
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
	var help *helpRequest
	if errors.As(err, &help) {
		return writeCommandHelp(help.flags, stdout, stderr)
	}
	if err == nil {
		err = errors.New("unexpected positional argument")
	}
	if jsonMode {
		return commandError(command, "error", "usage", err, nil, true, stdout, stderr, exitUsage)
	}
	if _, writeErr := fmt.Fprintf(stderr, "%s: %v\n%s\n", command, err, usageHint(command)); writeErr != nil {
		return presentationError(writeErr, stderr)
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
