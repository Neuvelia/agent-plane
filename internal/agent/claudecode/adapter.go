// Package claudecode implements the explicitly selected, installed Claude Code
// CLI protocol in non-interactive print mode (`claude -p`).
//
// Every protocol detail that comes from the F1.2b plan rather than from a run
// against the real CLI is marked ASSUMED(spike) so the pending spike (plan
// step 0) can find and confirm it. Nothing marked so has been verified.
package claudecode

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/proctree"
)

// maxRecord bounds one stream-json record, one capability probe response and
// the final structured result.
const maxRecord = 1 << 20

// resultSchema is the JSON Schema handed to --json-schema. It matches
// parseOutput: nonempty summary and ref, optional artifact name.
// ASSUMED(spike): the CLI accepts this schema inline and reports a conforming
// value in the `structured_output` field of the final `result` record.
const resultSchema = `{"type":"object","additionalProperties":false,"required":["summary","artifacts"],"properties":{"summary":{"type":"string","minLength":1},"artifacts":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["ref"],"properties":{"ref":{"type":"string","minLength":1},"name":{"type":"string"}}}}}}`

// Adapter never forwards the ambient environment. Binary must be absolute. A
// granted secret_env value reaches only the environment of the task process,
// never a capability probe.
type Adapter struct {
	Binary string
	// Workspaces supplies the Git workspace evidence; the composition root
	// provides it so this package imports no other adapter. Execute fails with
	// claude_workspace when it is nil.
	Workspaces Workspaces
	// Termination tunes how a cancelled process tree is stopped. The zero value
	// selects proctree's defaults.
	Termination proctree.Policy
}

// ID returns the logical adapter identifier used by graphs and the CLI.
func (Adapter) ID() agent.AdapterID { return "claude" }

// AcceptsSecret names the login variables secret_env may set (ADR-0101): the
// API key or the account token. Naming both is refused at execution.
func (Adapter) AcceptsSecret(variable string) bool {
	return variable == apiKeyName || variable == accountTokenName
}

// Error retains a cause for programmatic inspection but prints only a safe message.
type Error struct {
	Code, Message string
	cause         error
}

func (e *Error) Error() string { return "claude " + e.Code + ": " + e.Message }

// Unwrap exposes the retained cause to errors.Is and errors.As.
func (e *Error) Unwrap() error { return e.cause }

// diagnosticCodes is the finite claude_* vocabulary, without the prefix. The
// "progress" code is reserved: it is part of the vocabulary but no code path
// produces it today (progress parsing rejects through claude_result).
var diagnosticCodes = map[string]bool{
	"detection": true, "unsupported_platform": true, "unsupported_capability": true, "environment": true,
	"workspace": true, "git": true, "start": true, "shutdown": true, "cancelled": true,
	"process_exit": true, "result": true, "progress": true,
}

// DiagnosticCode maps the error to the finite claude_* vocabulary; an unknown
// code reports as claude_process_exit.
func (e *Error) DiagnosticCode() string {
	if diagnosticCodes[e.Code] {
		return "claude_" + e.Code
	}
	return "claude_process_exit"
}

func fail(code, message string, cause error) error {
	return &agent.ExecutionError{AdapterID: "claude", Kind: agent.ErrorKind("claude_" + code), Cause: &Error{Code: code, Message: message, cause: cause}}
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
	args      []string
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
	// A private HOME may hold CLI config or credential caches, so a failed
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
// user's next Git command whether or not the run succeeded, and the outcome
// (exit, cancellation, bad result) must not hide it.
func (a Adapter) run(ctx context.Context, inv invocation, normalized func(events.Type, events.Payload)) (agent.AgentExecutionOutput, error) {
	var out agent.AgentExecutionOutput
	pctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream := newProgress(a.Workspaces, inv.workspace, normalized, cancel)
	runErr := runProcess(pctx, cliproc.Spec{Binary: a.Binary, Args: inv.args, Env: inv.env, Dir: inv.workspace, Stdin: strings.NewReader(inv.prompt), Stdout: stream, Policy: a.Termination})
	if err := a.evidence().Verify(ctx, inv.guard); err != nil {
		return out, cliproc.WithTermination(err, runErr)
	}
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
	// Execute may be called without Detect; a relative binary would resolve
	// against the workspace the agent writes to.
	if !filepath.IsAbs(a.Binary) {
		return inv, fail("detection", "configure an absolute --claude-bin path", nil)
	}
	prompt, err := buildPrompt(in)
	if err != nil {
		return inv, err
	}
	mode, err := authModeFor(in.EnvironmentRefs, in.SecretEnv.Names())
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
	if err := accountTokenGuard(mode, env, workspace); err != nil {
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
	return invocation{workspace: workspace, prompt: prompt, args: arguments(mode), env: append(env, modeEnvironment(mode, home)...), private: home, observed: observed, guard: guard}, nil
}

// processFailure maps a stream rejection or a process failure to a safe error.
// A stream rejection wins: it cancelled the process itself.
func processFailure(ctx context.Context, stream *progress, err error) error {
	if stream.err != nil {
		return cliproc.WithTermination(stream.err, err)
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
	return fail("process_exit", "Claude Code execution failed; raw provider output withheld", err)
}

var _ agent.SecretAdapter = Adapter{}
var _ agent.NormalizedProgressAdapter = Adapter{}
