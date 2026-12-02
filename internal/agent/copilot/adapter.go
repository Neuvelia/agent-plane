// Package copilot implements the explicitly selected, installed GitHub Copilot
// CLI protocol in non-interactive mode (`copilot -p`).
//
// Every protocol detail that comes from the F1.2f plan rather than from a run
// against the real CLI is marked ASSUMED(spike) so the pending spike (plan
// step 0) can find and confirm it. Nothing marked so has been verified.
package copilot

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"agentplane/internal/agent"
	"agentplane/internal/agent/cliproc"
	"agentplane/internal/domain/events"
	"agentplane/internal/proctree"
)

// adapterID is the logical adapter identifier; it equals the capability row id
// (ADR-0025).
const adapterID agent.AdapterID = "copilot"

// maxRecord bounds one JSONL record, one capability probe response and the
// final result message.
const maxRecord = 1 << 20

// Adapter never forwards the ambient environment. Binary must be absolute.
type Adapter struct {
	Binary string
	// Workspaces supplies the Git workspace evidence; the composition root
	// provides it so this package imports no other adapter. Execute fails with
	// copilot_workspace when it is nil.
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
	// private HOME (owner decision A, ADR-0056 "Workspace configuration").
	// Empty skips nothing.
	UserHome string
}

// ID returns the logical adapter identifier used by graphs and the CLI.
func (Adapter) ID() agent.AdapterID { return adapterID }

// Error retains a cause for programmatic inspection but prints only a safe message.
type Error struct {
	Code, Message string
	cause         error
}

// Error returns the safe message: the code and a message without provider output.
func (e *Error) Error() string { return "copilot " + e.Code + ": " + e.Message }

// Unwrap exposes the retained cause to errors.Is and errors.As.
func (e *Error) Unwrap() error { return e.cause }

// diagnosticCodes is the finite copilot_* vocabulary, without the prefix. No
// copilot_policy code exists until the spike shows a distinct signal for a
// Copilot policy that disables the CLI for the account or organisation.
var diagnosticCodes = map[string]bool{
	"detection": true, "unsupported_platform": true, "unsupported_capability": true, "environment": true,
	"workspace": true, "workspace_config": true, "git": true, "start": true, "shutdown": true, "cancelled": true,
	"process_exit": true, "result": true, "permissions": true,
}

// DiagnosticCode maps the error to the finite copilot_* vocabulary; an unknown
// code reports as copilot_process_exit.
func (e *Error) DiagnosticCode() string {
	if diagnosticCodes[e.Code] {
		return "copilot_" + e.Code
	}
	return "copilot_process_exit"
}

func fail(code, message string, cause error) error {
	return &agent.ExecutionError{AdapterID: adapterID, Kind: agent.ErrorKind("copilot_" + code), Cause: &Error{Code: code, Message: message, cause: cause}}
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
	observed  Observation
	guard     agent.GitGuard
}

func (a Adapter) execute(ctx context.Context, in agent.AgentExecutionInput, normalized func(events.Type, events.Payload)) (agent.AgentExecutionOutput, error) {
	inv, err := a.prepare(ctx, in)
	if err != nil {
		return agent.AgentExecutionOutput{}, err
	}
	out, err := a.run(ctx, inv, normalized)
	// A private HOME may hold CLI config, session state or credential caches, so
	// a failed removal is always reported: it fails an otherwise successful run,
	// and is added to an earlier error without replacing its kind.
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
// user's next Git command whether or not the run succeeded, and the outcome
// (exit, cancellation, bad result) must not hide it.
func (a Adapter) run(ctx context.Context, inv invocation, normalized func(events.Type, events.Payload)) (agent.AgentExecutionOutput, error) {
	var out agent.AgentExecutionOutput
	pctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream := newProgress(a.Workspaces, inv.workspace, normalized, cancel)
	runErr := runProcess(pctx, cliproc.Spec{Binary: a.Binary, Args: arguments(), Env: inv.env, Dir: inv.workspace, Stdin: strings.NewReader(inv.prompt), Stdout: stream, Policy: a.Termination})
	if err := a.evidence().Verify(ctx, inv.guard); err != nil {
		return out, withTerminationOf(err, runErr)
	}
	// A configuration path planted during the run would steer the next run, so
	// it fails this one on every exit path; the Git guard keeps precedence.
	if err := checkWorkspaceConfig(inv.workspace, a.configWalk()); err != nil {
		return out, withTerminationOf(err, runErr)
	}
	// A denied tool call without a rejection is a permission failure whatever the
	// exit status says, so the stream is settled before the process failure is read.
	stream.flush(ctx.Err() != nil)
	if err := processFailure(ctx, stream, runErr); err != nil {
		return out, err
	}
	if err := stream.finish(); err != nil {
		return out, err
	}
	files, err := a.evidence().Changed(ctx, inv.observed)
	if err != nil {
		return out, err
	}
	result := *stream.result
	result.ChangedFiles = files
	return result, nil
}

// prepare validates every input and creates the private directory last, so a
// failure before that point leaves nothing to clean up.
func (a Adapter) prepare(ctx context.Context, in agent.AgentExecutionInput) (invocation, error) {
	var inv invocation
	prompt, err := buildPrompt(in)
	if err != nil {
		return inv, err
	}
	env, err := environment(in.EnvironmentRefs)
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
	home, err := newPrivateHome(workspace)
	if err != nil {
		return inv, err
	}
	return invocation{workspace: workspace, prompt: prompt, env: append(env, adapterEnvironment(home)...), private: home, observed: observed, guard: guard}, nil
}

// withTerminationOf copies the process-tree termination record of runErr onto
// err, so a copilot_git result still reports how the tree was stopped (and
// whether processes leaked) to the trace.
func withTerminationOf(err, runErr error) error {
	var source, target *agent.ExecutionError
	if !errors.As(runErr, &source) || !errors.As(err, &target) || target.Termination != nil {
		return err
	}
	if outcome := source.ProcessTermination(); outcome != nil {
		copied := *outcome
		target.Termination = &copied
	}
	return err
}

// processFailure maps a stream rejection or a process failure to a safe error.
// A stream rejection wins: it cancelled the process itself. The CLI documents
// no exit codes besides 0 and a general failure (ASSUMED(spike)), so every
// nonzero status is copilot_process_exit and never carries provider output.
func processFailure(ctx context.Context, stream *progress, err error) error {
	if stream.err != nil {
		return stream.err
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
	return fail("process_exit", "Copilot CLI execution failed; raw provider output withheld", err)
}

var _ agent.AgentAdapter = Adapter{}
var _ agent.NormalizedProgressAdapter = Adapter{}
