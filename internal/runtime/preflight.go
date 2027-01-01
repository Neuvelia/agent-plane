package runtime

import (
	"context"
	"errors"
	"fmt"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
	"maps"
	"unicode/utf8"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// runPreparation contains only values established before a run starts.
type runPreparation struct {
	plan              *graph.BindingPlan
	graphInputs       map[string]graph.Value
	redactionTemplate *logRedactor
	// grants holds the resolved secret environment of each assigned node. The
	// values stay in memory and are read only where a node process is started.
	grants        map[string]secrets.Env
	scopes        map[string][]string
	scopeRedacted map[string]bool
	// policy holds the permissions report and the policy_evaluated payloads
	// (F3.9a T4); its zero value emits nothing.
	policy    policyPreparation
	isolation isolationPlan
	golden    map[string]goldenProof
	// checks is what preflight established for the confined test_command Gates.
	checks checkConfinements
	diffs  *diffRecorder
	limit  int
	// runCtx is the run context and cancelRun cancels it with a typed cause
	// (runContext); both are set by Run before the run is initialized.
	runCtx    context.Context
	cancelRun context.CancelCauseFunc
}

// redactionPreparationError passes a structured preflight diagnostic through
// untouched so callers keep errors.As and its exact text, and labels any other
// failure as a redaction problem without implying it came only from --redact-env.
func redactionPreparationError(err error) error {
	var preflight *run.PreflightError
	if errors.As(err, &preflight) {
		return err
	}
	return fmt.Errorf("invalid redactions: %w", err)
}

// effectiveConcurrency is the per-run bound on concurrently running nodes:
// Options.MaxConcurrency, or the conservative default of one when it is zero.
// run_started records it (ADR-0064 decision 4).
func effectiveConcurrency(options Options) int {
	if options.MaxConcurrency == 0 {
		return 1
	}
	return options.MaxConcurrency
}

// bindRun compiles the bindings of a run and checks its graph inputs.
type bindRun func(*graph.Definition, map[string]graph.Value) (*graph.BindingPlan, map[string]graph.Value, error)

// preflightRequest is one preflight: what runs, with what, and how its graph
// inputs are checked.
type preflightRequest struct {
	definition *graph.Definition
	inputs     map[string]graph.Value
	executor   Executor
	options    Options
	bind       bindRun
	// asks lists the human nodes that need Options.Decisions.
	asks []string
	// idle lists the nodes that will not execute, kept by a resume.
	idle []string
}

func preflightRun(ctx context.Context, definition *graph.Definition, inputs map[string]graph.Value, executor Executor, options Options) (runPreparation, error) {
	return preflight(ctx, preflightRequest{definition: definition, inputs: inputs, executor: executor, options: options, bind: compileRunBindings, asks: firstHumanNode(definition)})
}

// preflight checks request under the owner of its processes, if it has one.
func preflight(ctx context.Context, request preflightRequest) (runPreparation, error) {
	if err := checkRequest(ctx, request); err != nil {
		return runPreparation{}, err
	}
	owned, done, err := ownedChecks(ctx, request.options)
	if err != nil {
		return runPreparation{}, err
	}
	defer done()
	return prepareRun(owned, request)
}

// ownedChecks is ctx for checks before the run begins, with the owner of their
// processes, if there is one. Call done when they ended.
func ownedChecks(ctx context.Context, options Options) (owned context.Context, done func(), err error) {
	if options.OwnPreflight == nil {
		return ctx, func() {}, nil
	}
	owned, done, ok := options.OwnPreflight(ctx)
	if !ok {
		return nil, nil, context.Canceled
	}
	return owned, done, nil
}

func prepareRun(ctx context.Context, request preflightRequest) (runPreparation, error) {
	definition, executor, options := request.definition, request.executor, request.options
	redactions := append([]string(nil), options.LogRedactions...)
	redactionTemplate, err := preflightRedactions(executor, options, redactions)
	if err != nil {
		return runPreparation{}, err
	}
	plan, graphInputs, err := request.bind(definition, request.inputs)
	if err != nil {
		return runPreparation{}, err
	}

	policy, resolution, err := admitAndResolveSecrets(ctx, request, redactions)
	if err != nil {
		return runPreparation{}, err
	}
	if resolution.template != nil {
		redactionTemplate = resolution.template
	}
	if err := policy.finishPolicy(definition.ID, redactionTemplate); err != nil {
		return runPreparation{}, err
	}

	prepared := runPreparation{
		plan:              plan,
		graphInputs:       graphInputs,
		redactionTemplate: redactionTemplate,
		grants:            resolution.grants,
		policy:            policy,
		limit:             effectiveConcurrency(options),
	}
	if err := prepared.checkNodes(ctx, request); err != nil {
		return runPreparation{}, err
	}
	prepared.diffs, err = openAttemptDiffs(ctx, definition, options, redactions, redactionTemplate)
	if err != nil {
		return runPreparation{}, err
	}
	return prepared, nil
}

// checkRequest rejects a request that no preflight step can judge.
func checkRequest(ctx context.Context, request preflightRequest) error {
	options := request.options
	if ctx == nil {
		return errors.New("run context is nil")
	}
	if request.executor == nil {
		return errors.New("node executor is nil")
	}
	if options.MaxConcurrency < 0 {
		return fmt.Errorf("max concurrency must not be negative: %d", options.MaxConcurrency)
	}
	if options.AcceptedValues != nil && options.Persist == nil {
		return errors.New("runtime options: AcceptedValues requires Persist")
	}
	return nil
}

// checkNodes validates what the nodes of the graph ask of the run: unit scopes,
// loops, isolation, golden proofs, confined checks and human decisions, in that
// order.
func (p *runPreparation) checkNodes(ctx context.Context, request preflightRequest) error {
	definition, options := request.definition, request.options
	var err error
	p.scopes, p.scopeRedacted, err = unitScopes(definition, p.redactionTemplate)
	if err != nil {
		return err
	}
	running := executing(definition, request.idle)
	if err := preflightLoops(ctx, running, request.executor); err != nil {
		return err
	}
	p.isolation, err = preflightIsolation(ctx, definition, options)
	if err != nil {
		return err
	}
	p.golden, err = preflightGolden(ctx, running, options, p.isolation, p.policy.launch)
	if err != nil {
		return err
	}
	p.checks, err = preflightCheckConfinement(ctx, running, request.executor, p.policy.launch)
	if err != nil {
		return err
	}
	return preflightHuman(definition, options.Decisions, request.asks)
}

// executing is definition without the idle nodes: a node that will not execute
// needs no adapter, so none is asked for.
func executing(definition *graph.Definition, idle []string) *graph.Definition {
	if len(idle) == 0 {
		return definition
	}
	remaining := *definition
	remaining.Nodes = maps.Clone(definition.Nodes)
	for _, id := range idle {
		delete(remaining.Nodes, id)
	}
	return &remaining
}

// admitAndResolveSecrets is F3.9 requirement 9: the policy stage decides and
// admits before any secret is read; policy_evaluated is completed by the
// caller once the redaction set is final.
func admitAndResolveSecrets(ctx context.Context, request preflightRequest, redactions []string) (policyPreparation, secretResolution, error) {
	definition, executor, options := request.definition, request.executor, request.options
	policy, err := preflightPolicy(ctx, definition, options.Policy, request.idle)
	if err != nil {
		return policyPreparation{}, secretResolution{}, err
	}
	if err := checkLaunchDelivery(definition, policy.launch, executor); err != nil {
		return policyPreparation{}, secretResolution{}, err
	}
	resolution, err := preflightSecrets(ctx, definition, executor, options, redactions)
	if err != nil {
		return policyPreparation{}, secretResolution{}, err
	}
	return policy, resolution, nil
}

// preflightRedactions builds the --redact-env redaction template and applies
// the UTF-8 rules of the features that rewrite redacted text.
func preflightRedactions(executor Executor, options Options, redactions []string) (*logRedactor, error) {
	redactionTemplate, err := newRedactionSet(redactions, nil)
	if err != nil {
		return nil, redactionPreparationError(err)
	}

	// Byte logs serialize as base64, but normalized/evidence string observation
	// must not let JSON manufacture replacement runes after secret redaction.
	if _, observed := executor.(ObservedExecutor); observed {
		for _, value := range redactions {
			if !utf8.ValidString(value) {
				return nil, errors.New("invalid observed redactions: values must be valid UTF-8")
			}
		}
		if !utf8.Valid(redactionTemplate.marker) {
			return nil, errors.New("invalid observed redactions: no UTF-8-safe secret-absent marker is available")
		}
	}

	if err := preflightValueRecording(options.RecordValues, redactions, redactionTemplate); err != nil {
		return nil, err
	}
	return redactionTemplate, nil
}

// compileRunBindings validates the graph bindings and the supplied inputs and
// returns the binding plan with a stable snapshot of the inputs.
func compileRunBindings(definition *graph.Definition, inputs map[string]graph.Value) (*graph.BindingPlan, map[string]graph.Value, error) {
	plan, validation := graph.CompileBindings(definition)
	if !validation.Valid() {
		return nil, nil, &run.PreflightError{Diagnostics: validation}
	}
	inputValidation := plan.ValidateGraphInputs(inputs)
	if !inputValidation.Valid() {
		return nil, nil, &run.PreflightError{Diagnostics: inputValidation}
	}
	// Run inputs are a stable snapshot even if the caller reuses its map.
	graphInputs := make(map[string]graph.Value, len(inputs))
	for name, value := range inputs {
		graphInputs[name] = value
	}
	return plan, graphInputs, nil
}

// initializeRun starts the event stream after preflight has accepted all
// inputs and capabilities. Its setup order matches the former Run body.
func initializeRun(ctx context.Context, definition *graph.Definition, options Options, prepared runPreparation) (*runMachine, map[string][]string, error) {
	machine, err := newRunMachine(ctx, definition, options)
	if err != nil {
		return nil, nil, err
	}
	// The run context and the cancel handle are in place before run_started, so
	// a client that saw run_started can always cancel the run (ADR-0079). The
	// cancel lock is held until the graph inputs are recorded, so a cancel that
	// arrives meanwhile waits and never precedes run_started or splits it from
	// the graph inputs.
	machine.ctx, machine.cancelRun = prepared.runCtx, prepared.cancelRun
	machine.cancelMu.Lock()
	options.CancelHandle.attach(machine)
	machine.record("", "", string(run.RunRunning))
	machine.configure(definition, options, prepared)
	// Graph inputs are recorded directly after run_started, before any other fact.
	machine.recordGraphInputs(prepared.graphInputs)
	machine.cancelMu.Unlock()
	dependencies, err := machine.enroll(ctx, definition, prepared)
	if err != nil {
		return nil, nil, err
	}
	return machine, dependencies, nil
}

// configure gives a started run what preflight and the options established.
func (machine *runMachine) configure(definition *graph.Definition, options Options, prepared runPreparation) {
	machine.definition = definition
	machine.decisions = options.Decisions
	machine.values = newValueRecorder(options.RecordValues, prepared.redactionTemplate)
	machine.resultRedactor = newResultRedactor(prepared.redactionTemplate)
	machine.diffs = prepared.diffs
	machine.grants = prepared.grants
	machine.policy = prepared.policy.evaluated
	machine.launch = prepared.policy.launch
	machine.writes = prepared.policy.writes
	machine.contained = prepared.policy.contained
	machine.redaction = prepared.redactionTemplate
	machine.scanner = options.WorkspaceScanner
	machine.golden = prepared.golden
	machine.checkRoots = prepared.checks.roots
}

// enroll registers the units, identifies the workspaces and derives the node
// dependencies of a started run.
func (machine *runMachine) enroll(ctx context.Context, definition *graph.Definition, prepared runPreparation) (map[string][]string, error) {
	for _, id := range definition.Units {
		if err := machine.units.register(id, machine.result.RunID, machine.nodes[id].NodeRunID, machine.result.GraphVersion, prepared.scopes[id], prepared.scopeRedacted[id]); err != nil {
			return nil, err
		}
	}
	if definition.Units != nil {
		machine.workspaces = inspectWorkspaces(ctx, definition)
		machine.isolation = prepared.isolation
		for id := range prepared.isolation.nodes {
			machine.workspaces[id] = isolatedIdentity(machine.nodes[id].NodeRunID)
		}
		machine.reportScopeConflicts(definition)
	}
	dependencies := make(map[string][]string, len(machine.ids))
	for _, id := range machine.ids {
		dependencies[id], _ = prepared.plan.Dependencies(id) // CompileBindings validated every node.
	}
	machine.upstream = dependencies
	return dependencies, nil
}
