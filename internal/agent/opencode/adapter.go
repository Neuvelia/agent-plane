// Package opencode implements the explicitly selected, installed OpenCode CLI
// protocol in non-interactive mode (`opencode run`).
//
// Every protocol detail that comes from the F1.2g plan rather than from a run
// against the real CLI is marked ASSUMED(spike) so the pending spike (plan
// step 0) can find and confirm it. Nothing marked so has been verified.
package opencode

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/proctree"
)

// adapterID is the logical adapter identifier; it equals the capability row id
// (ADR-0025).
const adapterID agent.AdapterID = "opencode"

// maxRecord bounds one JSON event record, one capability probe response and
// the final result message.
const maxRecord = 1 << 20

// Adapter never forwards the ambient environment. Binary must be absolute and
// Model a PROVIDER/MODEL name (ADR-0057 D2: one model per run, from the CLI).
type Adapter struct {
	Binary string
	// Model is passed as --model; Execute fails with opencode_model when it is
	// not a valid PROVIDER/MODEL name. Detect does not need it.
	Model string
	// Workspaces supplies the Git workspace evidence; the composition root
	// provides it so this package imports no other adapter. Execute fails with
	// opencode_workspace when it is nil.
	Workspaces Workspaces
	// Termination tunes how a cancelled process tree is stopped. The zero value
	// selects proctree's defaults.
	Termination proctree.Policy
	// configBoundary is the last ancestor directory the configuration check
	// inspects; empty means the filesystem root. Only tests set it, so they do
	// not depend on files above their temp directory.
	configBoundary string
	// UserHome is the real user's home directory, supplied by the composition
	// root. The ancestor walk of the configuration check skips
	// userLevelConfigFiles in that directory, because the CLI runs with a
	// private HOME (owner decision A, ADR-0057 "Workspace configuration"). Empty
	// skips nothing.
	UserHome string
}

// ID returns the logical adapter identifier used by graphs and the CLI.
func (Adapter) ID() agent.AdapterID { return adapterID }

// AcceptsSecret reports whether secret_env may set variable (ADR-0101): the key
// variable of the provider of Model, unless the adapter owns the name.
func (a Adapter) AcceptsSecret(variable string) bool {
	return slices.Contains(loginVariables(a.Model), variable) && environmentRules().Settable(variable)
}

// Error retains a cause for programmatic inspection but prints only a safe message.
type Error struct {
	Code, Message string
	cause         error
}

// Error returns the safe message, prefixed with the code; it never carries the cause.
func (e *Error) Error() string { return "opencode " + e.Code + ": " + e.Message }

// Unwrap exposes the retained cause to errors.Is and errors.As.
func (e *Error) Unwrap() error { return e.cause }

// diagnosticCodes is the finite opencode_* vocabulary, without the prefix.
var diagnosticCodes = map[string]bool{
	"detection": true, "unsupported_platform": true, "unsupported_capability": true, "environment": true,
	"workspace": true, "git": true, "start": true, "shutdown": true, "cancelled": true,
	"process_exit": true, "result": true, "config": true, "model": true,
}

// DiagnosticCode maps the error to the finite opencode_* vocabulary; an unknown
// code reports as opencode_process_exit.
func (e *Error) DiagnosticCode() string {
	if diagnosticCodes[e.Code] {
		return "opencode_" + e.Code
	}
	return "opencode_process_exit"
}

func fail(code, message string, cause error) error {
	return &agent.ExecutionError{AdapterID: adapterID, Kind: agent.ErrorKind("opencode_" + code), Cause: &Error{Code: code, Message: message, cause: cause}}
}

// Execute runs the task without progress observation.
func (a Adapter) Execute(ctx context.Context, in agent.AgentExecutionInput) (agent.AgentExecutionOutput, error) {
	return a.execute(ctx, in, nil)
}

// ExecuteWithNormalizedProgress runs the task and reports normalized public
// progress. Provider records, reasoning, tool contents and stderr stay private.
func (a Adapter) ExecuteWithNormalizedProgress(ctx context.Context, in agent.AgentExecutionInput, normalized func(events.Type, events.Payload)) (agent.AgentExecutionOutput, error) {
	return a.execute(ctx, in, normalized)
}

// invocation is everything prepared before the child starts.
type invocation struct {
	workspace string
	prompt    string
	env       []string
	private   string
	config    []byte
	observed  Observation
	guard     agent.GitGuard
	// keyField is the graph field a rejected provider key came from.
	keyField string
}

func (a Adapter) execute(ctx context.Context, in agent.AgentExecutionInput, normalized func(events.Type, events.Payload)) (agent.AgentExecutionOutput, error) {
	inv, err := a.prepare(ctx, in)
	if err != nil {
		return agent.AgentExecutionOutput{}, err
	}
	out, err := a.run(ctx, inv, normalized)
	// A private HOME may hold provider state or credential caches, so a failed
	// removal is always reported: it fails an otherwise successful run, and is
	// added to an earlier error without replacing its kind.
	cleanup := removePrivate(inv.private)
	switch {
	case cleanup == nil:
		return out, err
	case err == nil:
		return agent.AgentExecutionOutput{}, cleanup
	default:
		return out, fmt.Errorf("%w; also %w", err, cleanup)
	}
}

// run starts the child and turns its evidence into the output. Git control
// files are verified on every path once the child has run, and a change there
// wins over any other failure: a planted hook or config is a hazard for the
// user's next Git command whether or not the run succeeded. The workspace
// configuration and the private config file come next, on every path too:
// either one changed means the permission boundary may not have held.
func (a Adapter) run(ctx context.Context, inv invocation, normalized func(events.Type, events.Payload)) (agent.AgentExecutionOutput, error) {
	var out agent.AgentExecutionOutput
	pctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream := newProgress(a.Workspaces, inv.workspace, normalized, cancel)
	runErr := runProcess(pctx, cliproc.Spec{Binary: a.Binary, Args: arguments(a.Model), Env: inv.env, Dir: inv.workspace, Stdin: strings.NewReader(inv.prompt), Stdout: stream, Policy: a.Termination})
	if err := a.evidence().Verify(ctx, inv.guard); err != nil {
		return out, cliproc.WithTermination(err, runErr)
	}
	if err := checkWorkspaceConfig(inv.workspace, a.configWalk()); err != nil {
		return out, cliproc.WithTermination(err, runErr)
	}
	if err := verifyConfig(inv.private, inv.config); err != nil {
		return out, cliproc.WithTermination(err, runErr)
	}
	stream.flush()
	if err := processFailure(ctx, stream, inv.keyField, runErr); err != nil {
		return out, err
	}
	result, err := stream.finish()
	if err != nil {
		return out, err
	}
	files, err := a.evidence().Changed(ctx, inv.observed)
	if err != nil {
		return out, err
	}
	result.ChangedFiles = files
	return result, nil
}

// prepare validates every input and creates the private directory last, so a
// failure before that point leaves nothing to clean up.
func (a Adapter) prepare(ctx context.Context, in agent.AgentExecutionInput) (invocation, error) {
	var inv invocation
	if err := ValidateModel(a.Model); err != nil {
		return inv, fail("model", "configure --opencode-model PROVIDER/MODEL with a valid provider and model name", err)
	}
	prompt, err := buildPrompt(in)
	if err != nil {
		return inv, err
	}
	env, err := environment(in.EnvironmentRefs, in.SecretEnv)
	if err != nil {
		return inv, err
	}
	workspace, err := a.evidence().Canonical(ctx, in.Workspace)
	if err != nil {
		return inv, err
	}
	if err = checkWorkspaceConfig(workspace, a.configWalk()); err != nil {
		return inv, err
	}
	observed, err := a.evidence().Begin(ctx, workspace)
	if err != nil {
		return inv, err
	}
	guard, err := a.evidence().Guard(ctx, workspace)
	if err != nil {
		return inv, err
	}
	return preparePrivate(invocation{workspace: workspace, prompt: prompt, env: env, observed: observed, guard: guard, keyField: keyField(in)})
}

// keyField names secret_env when it delivered a variable: it takes only the
// provider's key. Otherwise the key can only come from environment_refs.
func keyField(in agent.AgentExecutionInput) string {
	if len(in.SecretEnv.Names()) > 0 {
		return "secret_env"
	}
	return "environment_refs"
}

// preparePrivate creates the private HOME outside the workspace, writes the
// private config file into it before the child starts and completes the
// environment with the adapter constants.
func preparePrivate(inv invocation) (invocation, error) {
	home, err := newPrivateHome(inv.workspace)
	if err != nil {
		return invocation{}, err
	}
	config, err := writeConfig(home)
	if err != nil {
		_ = removePrivate(home)
		return invocation{}, err
	}
	inv.private, inv.config = home, config
	inv.env = append(inv.env, adapterEnvironment(home)...)
	return inv, nil
}

// processFailure maps a stream rejection, a reported model failure or a
// process failure to a safe error. A stream rejection wins: it cancelled the
// process itself. A model failure reported in the stream wins over the exit
// status, which does not tell it apart from other failures, but not over a
// cancellation by the caller.
func processFailure(ctx context.Context, stream *progress, keyField string, err error) error {
	if stream.err != nil {
		return cliproc.WithTermination(stream.err, err)
	}
	if stream.modelFailure && ctx.Err() == nil {
		return fail("model", "OpenCode rejected the provider or model (unknown model or missing credentials); check --opencode-model and the provider key in "+keyField+"; details withheld", nil)
	}
	if err == nil {
		return nil
	}
	var typed *agent.ExecutionError
	if errors.As(err, &typed) {
		return err
	}
	if ctx.Err() != nil {
		return fail("cancelled", "execution cancelled", err)
	}
	return fail("process_exit", "OpenCode execution failed; raw provider output withheld", err)
}

var _ agent.AgentAdapter = Adapter{}
var _ agent.NormalizedProgressAdapter = Adapter{}
var _ agent.SecretAdapter = Adapter{}
