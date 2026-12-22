package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/run"
	"agentplane/internal/gitstate"
)

// The check baseline (F1.4c, ADR-0067) runs a loop's Gate once before attempt 1.
// It is a round of its own in the batch: the worker observes, the coordinator
// records baseline_check and either offers the node its first attempt or ends
// it. It is not the F1.8 changed-files baseline (gitstate.Baseline).

const (
	// codeBaselineResidue marks an isolated node whose baseline left files that
	// would be integrated as the producer's change.
	codeBaselineResidue = "E_BASELINE_RESIDUE"
	// maxStderrLine bounds the stderr line quoted in a check_broken reason.
	maxStderrLine = 256
	brokenHint    = "a check that runs a file the change adds must test for it first"
)

// baselineOutcome marks a worker result as a baseline. fact is nil when the
// check gave no classification; the result's err then says why.
type baselineOutcome struct{ fact *events.BaselineCheckPayload }

// baselineStop ends a node whose baseline shows that no attempt can help.
type baselineStop struct {
	kind   run.FailureKind
	reason string
	cause  error
}

func (e *baselineStop) Error() string {
	if e.cause == nil {
		return e.reason
	}
	return e.reason + ": " + e.cause.Error()
}
func (e *baselineStop) Unwrap() error { return e.cause }

// takeBaseline reports, once per node, that its baseline must run now.
func (s *batchState) takeBaseline(id string, loop *graph.LoopDefinition) bool {
	if loop == nil || loop.Baseline == nil || s.baselined[id] {
		return false
	}
	s.baselined[id] = true
	return true
}

// runBaseline runs the embedded Gate with the producer's own inputs. The result
// has no error only for a red baseline after which attempt 1 may start.
func (m *runMachine) runBaseline(ctx context.Context, e Executor, request nodeWork, in map[string]graph.Value) completedNode {
	work := completedNode{id: request.id, loopBaseline: &baselineOutcome{}}
	before, err := worktreeSnapshot(ctx, request.isolated)
	if err != nil {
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
	work.loopBaseline.fact, work.err = classifyBaseline(gate)
	if work.err == nil {
		work.err = requireNoResidue(ctx, request.isolated, before)
	}
	return work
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
// red, a *baselineStop for a classification that stops the node, and the Gate's
// own operational error, without a fact, for a timeout, a signal or an
// inconsistent observation.
func classifyBaseline(gate completedNode) (*events.BaselineCheckPayload, error) {
	if gate.check == nil && !gate.checkInvalid && checkNotStarted(gate.err) {
		return stoppedBaseline(events.BaselineCheckPayload{Classification: events.BaselineCheckBroken, Reason: "check could not start; " + brokenHint}, gate.err)
	}
	if err := gateObservationError(gate); err != nil {
		return nil, err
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
	return stoppedBaseline(fact, nil)
}

func stoppedBaseline(fact events.BaselineCheckPayload, cause error) (*events.BaselineCheckPayload, error) {
	recorded, err := validBaseline(fact)
	if err != nil {
		return nil, err
	}
	return recorded, &baselineStop{kind: run.FailureKind(fact.Classification), reason: fact.Reason, cause: cause}
}

func validBaseline(fact events.BaselineCheckPayload) (*events.BaselineCheckPayload, error) {
	if err := fact.Validate(); err != nil {
		return nil, fmt.Errorf("invalid baseline observation: %w", err)
	}
	return &fact, nil
}

// checkNotStarted asks the Gate adapter's error whether the command never ran.
func checkNotStarted(err error) bool {
	var start interface{ CheckNotStarted() bool }
	return errors.As(err, &start) && start.CheckNotStarted()
}

func brokenReason(evidence events.GateEvidence) string {
	reason := fmt.Sprintf("check exited %d", *evidence.ExitCode)
	// Evidence keeps the start of the stream, so a cut one has no known last line.
	if line := lastLine(evidence.Stderr); line != "" && evidence.StderrOmitted == 0 {
		reason += ": " + line
	}
	return reason + "; " + brokenHint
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

// worktreeSnapshot observes the files of an isolated node that Git does not
// ignore; nil for a node in a shared workspace.
func worktreeSnapshot(ctx context.Context, d isolatedDirectories) (gitstate.Snapshot, error) {
	if d.workspace == nil {
		return nil, ctx.Err()
	}
	if err := d.check(ctx); err != nil {
		return nil, err
	}
	snapshot, err := gitstate.SnapshotNow(ctx, d.root())
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, &isolationError{code: codeBaselineResidue, err: fmt.Errorf("node %q: cannot tell which files the baseline check changes in the isolated worktree: %w", d.id, err)}
	}
	return snapshot, nil
}

// requireNoResidue fails an isolated node whose baseline changed files that Git
// does not ignore: the accepted unit is the whole worktree, so they would be
// integrated as the producer's change. A shared workspace has no such step.
func requireNoResidue(ctx context.Context, d isolatedDirectories, before gitstate.Snapshot) error {
	if d.workspace == nil {
		return nil
	}
	after, err := worktreeSnapshot(ctx, d)
	if err != nil {
		return err
	}
	changed := gitstate.ChangedSnapshots(before, after)
	if len(changed) == 0 {
		return nil
	}
	return &isolationError{code: codeBaselineResidue, err: fmt.Errorf("node %q: the baseline check changed %d file(s) in the isolated worktree, first %q, which would be integrated as the producer's change; let the check write only to ignored paths or outside the worktree", d.id, len(changed), changed[0])}
}

// acceptBaseline records a baseline and reports whether the node gets attempt
// 1. Otherwise the node has reached its terminal state.
func (m *runMachine) acceptBaseline(ctx context.Context, work completedNode) bool {
	node := m.nodes[work.id]
	if fact := work.loopBaseline.fact; fact != nil {
		m.appendEvent(events.Event{Type: events.BaselineCheck, NodeID: work.id, NodeRunID: node.NodeRunID, Payload: fact.Clone()})
	}
	if work.err == nil {
		return true
	}
	if ctx.Err() != nil && (errors.Is(work.err, context.Canceled) || errors.Is(work.err, context.DeadlineExceeded)) {
		m.transitionNode(work.id, run.NodeCancelled)
		return false
	}
	node.Failure = &run.Failure{NodeID: work.id, Kind: baselineFailureKind(work), Err: work.err}
	m.transitionNode(work.id, run.NodeFailed)
	return false
}

func baselineFailureKind(work completedNode) run.FailureKind {
	var stop *baselineStop
	switch {
	case errors.As(work.err, &stop):
		return stop.kind
	case work.shutdown:
		return run.FailureShutdown
	}
	return run.FailureExecutor
}
