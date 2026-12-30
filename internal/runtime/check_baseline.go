package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// The check baseline (F1.4c, ADR-0067) runs a loop's Gate once before attempt 1.
// It is a round of its own in the batch: the worker observes, the coordinator
// records baseline_check and either offers the node its first attempt or ends
// it. It is not the F1.8 changed-files baseline (gitstate.Baseline).

const (
	// maxStderrLine bounds the stderr line quoted in a check_broken reason.
	maxStderrLine = 256
	brokenHint    = "a check that runs a file the change adds must test for it first"
)

// baselineOutcome marks a worker result as a baseline. fact is nil when the
// check gave no classification; the result's err then says why. leftover is the
// worktree of a golden proof that could not be removed.
type baselineOutcome struct {
	fact     *events.BaselineCheckPayload
	leftover *run.RetainedWorkspace
}

// prove adds the golden proof to the recorded baseline. A proof that the event
// cannot hold is dropped, so the observed red baseline stays in the trace.
func (o *baselineOutcome) prove(golden *events.GoldenResult) error {
	fact := o.fact.Clone()
	fact.Golden = golden
	proven, err := validBaseline(fact)
	if err == nil {
		o.fact = proven
	}
	return err
}

// checkStop ends a node whose check shows that no attempt can help: its
// baseline, its golden proof, or a broken check of an attempt.
// It has no cause: a start failure's own error would show a path or OS text.
type checkStop struct {
	kind   run.FailureKind
	reason string
}

func (e *checkStop) Error() string { return e.reason }

// baselineError is a baseline without a classification. Its code goes into
// node_finished, because no baseline_check says what happened.
type baselineError struct {
	code string
	err  error
}

func (e *baselineError) Error() string          { return "check before attempt 1: " + e.err.Error() }
func (e *baselineError) Unwrap() error          { return e.err }
func (e *baselineError) DiagnosticCode() string { return e.code }

// operationalBaseline names why the Gate gave no classification: its own time
// limit, a signal, or anything else (lost evidence, inconsistent observation).
func operationalBaseline(err error) *baselineError {
	var signal interface{ CheckSignalled() bool }
	switch {
	case unconfinedStart(err): // the node's code says what failed, as for an attempt
		return &baselineError{code: CodeConfinementFailed, err: err}
	case errors.Is(err, context.DeadlineExceeded):
		return &baselineError{code: events.CodeBaselineTimeout, err: err}
	case errors.As(err, &signal) && signal.CheckSignalled():
		return &baselineError{code: events.CodeBaselineSignal, err: err}
	}
	return &baselineError{code: events.CodeBaselineError, err: err}
}

// takeBaseline reports, once per node, that its baseline must run now.
func (s *batchState) takeBaseline(id string, loop *graph.LoopDefinition) bool {
	if loop == nil || loop.Baseline == nil || s.baselined[id] {
		return false
	}
	s.baselined[id] = true
	return true
}

// runBaseline runs the embedded Gate with the producer's own inputs and, when it
// is red, the golden proof. The result has no error only when attempt 1 may
// start. Files the check leaves stay where they
// are, isolated or not (spec FR6): attempt 1 starts from them.
func (m *runMachine) runBaseline(ctx context.Context, e Executor, request nodeWork, in map[string]graph.Value) completedNode {
	work := completedNode{id: request.id, loopBaseline: &baselineOutcome{}}
	if err := request.isolated.check(ctx); err != nil {
		work.err = err
		return work
	}
	bound, err := baselineInputs(request.node.Loop, in)
	if err != nil {
		work.err = err
		return work
	}
	gate := m.invoke(ctx, e, request.id, request.node.Loop.GateNode(), bound, "", 0, nil, nil, nil, request.redactor)
	work.shutdown = gate.shutdown
	if err := ctx.Err(); err != nil {
		work.err = err
		return work
	}
	if gate.blocked != nil { // the Gate's command never ran: there is nothing to classify
		work.blocked, work.err = gate.blocked, gate.err // the refusal says why
		return work
	}
	work.loopBaseline.fact, work.err = classifyBaseline(gate)
	if work.err != nil {
		return work
	}
	// A red check ran and may have written: attempt 1 is not offered to a
	// worktree that already breaks paths.write.
	work = m.checkContained(ctx, request, work)
	if work.blocked != nil {
		work.err = work.blocked.cause()
	}
	if work.err != nil {
		return work
	}
	return m.proveGolden(ctx, goldenCheck{executor: e, request: request, bound: bound}, work)
}

// baselineInputs resolves the Gate inputs that exist before attempt 1.
func baselineInputs(loop *graph.LoopDefinition, in map[string]graph.Value) (map[string]graph.Value, error) {
	bound := map[string]graph.Value{}
	for _, b := range loop.BaselineBindings() {
		target := strings.TrimPrefix(b.To, "gate.inputs.")
		value, ok := in[strings.TrimPrefix(b.From, "node.inputs.")]
		if ok {
			bound[target] = value
		} else if loop.Gate.Inputs[target].Required {
			return nil, errors.New("required loop Gate binding has no baseline value")
		}
	}
	return bound, nil
}

// classifyBaseline maps the Gate's result to its fact. The error is nil only for
// red, a *checkStop for a classification that stops the node, and the Gate's
// operational error with a code, without a fact, for a timeout, a signal or an
// inconsistent observation.
func classifyBaseline(gate completedNode) (*events.BaselineCheckPayload, error) {
	if reason := startFailureReason(gate); reason != "" {
		return stoppedBaseline(events.BaselineCheckPayload{Classification: events.BaselineCheckBroken, Reason: reason})
	}
	if err := gateObservationError(gate); err != nil {
		return nil, operationalBaseline(err)
	}
	evidence := gate.check.Evidence[0] // a valid test_command check has exactly one, with an exit code
	fact := events.BaselineCheckPayload{Classification: events.ClassifyBaseline(*evidence.ExitCode), ExitCode: evidence.ExitCode, Check: gate.check}
	switch fact.Classification {
	case events.BaselineRed:
		return validBaseline(fact)
	case events.BaselineCheckBroken:
		fact.Reason = brokenReason(evidence)
	case events.BaselineGreen:
		fact.Reason = "check already passes before any change"
	}
	return stoppedBaseline(fact)
}

func stoppedBaseline(fact events.BaselineCheckPayload) (*events.BaselineCheckPayload, error) {
	recorded, err := validBaseline(fact)
	if err != nil {
		return nil, err
	}
	return recorded, &checkStop{kind: run.FailureKind(fact.Classification), reason: fact.Reason}
}

func validBaseline(fact events.BaselineCheckPayload) (*events.BaselineCheckPayload, error) {
	if err := fact.Validate(); err != nil {
		return nil, fmt.Errorf("invalid baseline observation: %w", err)
	}
	return &fact, nil
}

// startFailureReason is the fixed text for a check that never ran, or "" when it
// did. The Gate adapter's error says which part of the command was unusable.
func startFailureReason(gate completedNode) string {
	var start interface{ CheckStartFailure() (missingCwd bool) }
	switch {
	case gate.check != nil || gate.checkInvalid || !errors.As(gate.err, &start):
		return ""
	case start.CheckStartFailure():
		return "check could not start: its working directory is missing or not a directory; " + brokenHint
	}
	return "check could not start: its command is missing or cannot be executed; " + brokenHint
}

func brokenReason(evidence events.GateEvidence) string {
	return exitReason(evidence) + "; " + brokenHint
}

// exitReason names the exit code of the check and its last stderr line.
func exitReason(evidence events.GateEvidence) string {
	reason := fmt.Sprintf("check exited %d", *evidence.ExitCode)
	// Evidence keeps the start of the stream, so a cut one has no known last line.
	if line := lastLine(evidence.Stderr); line != "" && evidence.StderrOmitted == 0 {
		reason += ": " + line
	}
	return reason
}

// lastLine returns the last nonblank line of already redacted output as bounded
// text without control characters.
func lastLine(output []byte) string {
	text := strings.TrimSpace(strings.ToValidUTF8(string(output), string(utf8.RuneError)))
	line := strings.TrimSpace(text[strings.LastIndexByte(text, '\n')+1:])
	line = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, line)
	if len(line) <= maxStderrLine {
		return line
	}
	return strings.ToValidUTF8(line[:maxStderrLine], "")
}

// acceptBaseline records a baseline and reports whether the node gets attempt
// 1. Otherwise the node has reached its terminal state.
func (m *runMachine) acceptBaseline(ctx context.Context, work completedNode) bool {
	node := m.nodes[work.id]
	if fact := work.loopBaseline.fact; fact != nil {
		m.appendEvent(events.Event{Type: events.BaselineCheck, NodeID: work.id, NodeRunID: node.NodeRunID, Payload: fact.Clone()})
	}
	if left := work.loopBaseline.leftover; left != nil {
		m.abandoned = append(m.abandoned, *left)
	}
	if work.err == nil {
		return true
	}
	if m.wasStopped(ctx, work) {
		m.stopNode(work.id)
		return false
	}
	node.Failure = &run.Failure{NodeID: work.id, Kind: baselineFailureKind(work), Err: work.err}
	m.transitionNode(work.id, run.NodeFailed)
	return false
}

func baselineFailureKind(work completedNode) run.FailureKind {
	var stop *checkStop
	switch {
	case work.blocked != nil: // a workspace check wins, as for an attempt
		return run.FailurePolicyBlocked
	case errors.As(work.err, &stop):
		return stop.kind
	case work.shutdown:
		return run.FailureShutdown
	}
	return run.FailureExecutor
}
