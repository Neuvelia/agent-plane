package main

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/store"
)

// Warnings of the command itself, next to those of the plan.
const (
	warnFinishOnly   resume.WarningCode = "finish_only"
	warnNoEffect     resume.WarningCode = "flags_without_effect"
	warnRefUntouched resume.WarningCode = "integration_ref_untouched"

	warnAdapterBinaryChanged resume.WarningCode = "adapter_binary_changed"
)

// resumeWarnings is everything the operator is told before anything runs.
func resumeWarnings(plan resume.Plan, selection resume.Selection) []cliWarning {
	warnings := []cliWarning{}
	for _, w := range plan.Warnings {
		warnings = append(warnings, cliWarning{Code: w.Code, PIDs: w.PIDs, Text: w.Text})
	}
	add := func(code resume.WarningCode, text string) {
		warnings = append(warnings, cliWarning{Code: code, PIDs: []int{}, Text: text})
	}
	if plan.Finish.Ends() {
		add(warnFinishOnly, fmt.Sprintf("this resume only finishes the run as %s: no node is started", plan.Finish.State()))
		if len(selection.Approve)+len(selection.Reject)+len(selection.Retry) > 0 {
			add(warnNoEffect, "--approve, --reject and --retry have no effect on a resume that only finishes the run")
		}
	}
	if ref := plan.Untouched; ref != nil {
		add(warnRefUntouched, untouchedText(*ref))
	}
	return warnings
}

// untouchedText reports the integration ref a finishing resume left alone (FR6).
func untouchedText(ref resume.UntouchedIntegration) string {
	kept := "no commit, because no kept unit was integrated"
	if ref.KeptTip != "" {
		kept = ref.KeptTip
	}
	seen := "could not be read"
	switch {
	case ref.Observed && ref.Tip == "":
		seen = "does not exist"
	case ref.Observed:
		seen = "points to " + ref.Tip
	}
	return fmt.Sprintf("the integration ref of the run %s, the kept work is %s; it was left as it is", seen, kept)
}

// execute tells the operator what the plan says and runs it.
func (p preparedRun) execute(ctx context.Context) int {
	warnings := append(resumeWarnings(p.plan, p.request.selection), p.extra...)
	p.output.decorate = func(document *cliDocument) {
		document.RunID, document.Warnings = events.RunID(p.request.runID), &warnings
	}
	if err := announceWarnings(p.output, warnings, p.job.diagnostics); err != nil {
		return presentationError(err, p.output.stderr)
	}
	return p.output.execute(ctx, p.job)
}

func announceWarnings(o runOutput, warnings []cliWarning, diagnostics []graph.Diagnostic) error {
	if !o.jsonMode {
		if err := renderDiagnostics(o.stderr, diagnostics); err != nil {
			return err
		}
	}
	for _, w := range warnings {
		if _, err := fmt.Fprintf(o.stderr, "warning: %s: %s\n", w.Code, w.Text); err != nil {
			return err
		}
	}
	return nil
}

// interruptedError is a command cancelled before it started a node.
type interruptedError struct {
	err error
	// resumed is the run whose log it had already continued; empty when it
	// appended nothing.
	resumed events.RunID
}

func (e *interruptedError) Error() string { return e.err.Error() }
func (e *interruptedError) Unwrap() error { return e.err }

// resumeRefusedError is a refusal without an E_RESUME_* code.
type resumeRefusedError struct{ err error }

func (e *resumeRefusedError) Error() string { return e.err.Error() }
func (e *resumeRefusedError) Unwrap() error { return e.err }

func refused(err error) error { return &resumeRefusedError{err} }

// Codes the API gives to what `run` reports as a usage error; the command
// gives none.
const (
	redactionUnsetCode   = "redaction_variable_unset"
	redactionInvalidCode = "redaction_variable_invalid"
)

// resumeUsageError is what `run` reports as a usage error.
type resumeUsageError struct {
	err  error
	code string
}

func (e *resumeUsageError) Error() string { return e.err.Error() }

// invalidResumedGraph is a graph with the recorded version that does not
// validate. stored says that it is the graph stored with the run, so that only a
// new run helps.
type invalidResumedGraph struct {
	diagnostics []graph.Diagnostic
	stored      bool
}

func (e *invalidResumedGraph) Error() string {
	if e.stored {
		return "the graph stored with the run is no longer valid; " + needsNewRun
	}
	return "graph is invalid"
}

type heldSecretError struct{}

func (*heldSecretError) Error() string { return errGraphHoldsSecret.Error() }

var errRunUnknown = errors.New("no run to resume")

// reopenFailure maps the refusals of the store (FR2).
func reopenFailure(err error) error {
	var schema *store.UnsupportedSchemaError
	var format *store.FormatError
	switch {
	case errors.Is(err, store.ErrRunNotFound):
		return fmt.Errorf("%w: %w", errRunUnknown, err)
	case errors.Is(err, store.ErrRunLocked):
		return &resume.Refusal{Code: resume.CodeLocked, Detail: "the run is still running in another process"}
	case errors.Is(err, store.ErrRunTerminal):
		return &resume.Refusal{Code: resume.CodeTerminal, Detail: "the run has finished; only an interrupted run can be resumed"}
	case errors.As(err, &schema), errors.As(err, &format), errors.Is(err, store.ErrCorruptLog):
		return refused(err)
	}
	return err
}

// failureOf maps a resume that did not start to its exit code and report.
func (r resumeRequest) failureOf(err error) runFailure {
	var refusal *resume.Refusal
	var selection *resume.SelectionError
	var usage *resumeUsageError
	var invalid *invalidResumedGraph
	var secret *heldSecretError
	var uncoded *resumeRefusedError
	failed := func(exit int, kind string) runFailure {
		return runFailure{exit: exit, status: statusError, problem: &cliError{Kind: kind, Message: err.Error()}}
	}
	switch {
	case errors.As(err, &refusal):
		return r.refusalFailure(refusal)
	case errors.As(err, &selection), errors.As(err, &usage):
		return failed(exitUsage, "usage")
	case errors.As(err, &invalid):
		return runFailure{exit: exitGraph, status: statusInvalid, diagnostics: invalid.diagnostics}
	case errors.As(err, &secret):
		return failed(exitGraph, "graph")
	case errors.Is(err, errRunUnknown):
		return failed(exitRun, "input")
	case errors.As(err, &uncoded), errors.Is(err, resume.ErrInconsistentLog):
		return failed(exitRun, resumeErrorKind)
	}
	return startFailure(err)
}

func (r resumeRequest) refusalFailure(refusal *resume.Refusal) runFailure {
	problem := refusalLists(refusal)
	problem.Message = r.refusalText(refusal)
	return runFailure{exit: exitRun, status: statusError, problem: problem}
}

// refusalLists is what a refusal names, without its text.
func refusalLists(refusal *resume.Refusal) *cliError {
	problem := &cliError{Kind: resumeErrorKind, Code: refusal.Code, Nodes: refusal.Nodes, PIDs: refusal.PIDs}
	for _, path := range refusal.Paths {
		problem.Paths = append(problem.Paths, cliPath{NodeID: path.NodeID, Path: terminalSafe(path.Path), AcceptedBy: path.AcceptedBy})
	}
	for _, value := range refusal.Values {
		problem.Values = append(problem.Values, cliValue{NodeID: value.NodeID, Port: value.Port, SHA256: value.SHA256})
	}
	for _, step := range refusal.Steps {
		problem.Steps = append(problem.Steps, cliStep{NodeID: step.NodeID, DeletesWorktree: terminalSafe(step.DeletesWorktree), Decision: step.Decision})
	}
	return problem
}

// refusalText adds what only the command knows: the store it was given and the
// flags to repeat.
func (r resumeRequest) refusalText(refusal *resume.Refusal) string {
	text := refusal.Error()
	if r.storeGiven {
		terminate := "tarmind runs orphans " + r.runID + " --terminate"
		text = strings.Replace(text, "`"+terminate+"`", "`"+terminate+" --store-dir "+shellQuote(r.storeDir)+"`", 1)
	}
	if refusal.Code == resume.CodeUncertainNodes {
		text += "; repeat the command and add:"
		for _, id := range refusal.Nodes {
			text += " --retry " + shellQuote(id)
		}
	}
	return text
}

var plainShellWord = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// shellQuote makes text one word of a POSIX shell command the operator copies.
func shellQuote(text string) string {
	if plainShellWord.MatchString(text) {
		return text
	}
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}
