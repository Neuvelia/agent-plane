package main

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/Neuvelia/tarmind/internal/api"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/store"
)

// How the refusals of `runs resume` are answered by POST /runs/{id}/resume:
// the same codes and lists, with an HTTP status in place of the exit code.

// Codes of the refusals that have no E_RESUME_* code.
const (
	resumeRefusedCode        = "resume_refused"
	resumeOtherWorkspaceCode = "resume_other_workspace"
)

// otherWorkspaceError is a resume that `serve` cannot run where it works.
type otherWorkspaceError struct{ runID string }

func (e *otherWorkspaceError) Error() string {
	return "the run was started in another directory than the one this server works in; run `tarmind runs resume " +
		shellQuote(e.runID) + "` with --store-dir set to the store of this server"
}

// reword replaces the refusal for a workspace that exists and is not the one
// `serve` works in: the command would resume that run.
func (h *serveHost) reword(err error) error {
	var refusal *resume.Refusal
	if !h.elsewhere || !errors.As(err, &refusal) || refusal.Code != resume.CodeWorkspaceMissing {
		return err
	}
	return &otherWorkspaceError{}
}

// resumeRefusalOf is what the route answers for err, which left the log as it
// was. loaded is what was read before the refusal, as far as it got.
func resumeRefusalOf(ctx context.Context, loaded loadedResume, err error) error {
	var start *api.StartError
	var refusal *resume.Refusal
	var elsewhere *otherWorkspaceError
	var interrupted *interruptedError
	switch {
	case errors.As(err, &start):
		return start
	case errors.As(err, &interrupted):
		return &api.StartError{Status: http.StatusServiceUnavailable, Code: "shutting_down", Message: "the server is shutting down"}
	case errors.As(err, &refusal):
		return refusedResume(refusal)
	case errors.As(err, &elsewhere):
		elsewhere.runID = runIDOf(loaded)
		return &api.StartError{Status: http.StatusConflict, Code: resumeOtherWorkspaceCode, Message: elsewhere.Error()}
	}
	if problem := unreadableRun(err); problem != nil {
		return problem
	}
	return uncodedRefusal(ctx, loaded, err)
}

func runIDOf(loaded loadedResume) string {
	if len(loaded.log) == 0 {
		return ""
	}
	return string(loaded.log[0].RunID)
}

// refusedResume is a refusal with an E_RESUME_* code.
func refusedResume(refusal *resume.Refusal) *api.StartError {
	lists := refusalLists(refusal)
	problem := &api.StartError{Status: http.StatusConflict, Code: string(refusal.Code), Message: refusal.Error(), Nodes: lists.Nodes, PIDs: lists.PIDs}
	for _, value := range lists.Values {
		problem.Values = append(problem.Values, api.RefusedValue{NodeID: value.NodeID, Port: value.Port, SHA256: value.SHA256})
	}
	for _, path := range lists.Paths {
		problem.Paths = append(problem.Paths, api.RefusedPath{NodeID: path.NodeID, Path: path.Path, AcceptedBy: path.AcceptedBy})
	}
	for _, step := range lists.Steps {
		problem.Steps = append(problem.Steps, api.RefusedStep{NodeID: step.NodeID, DeletesWorktree: step.DeletesWorktree, Decision: step.Decision})
	}
	switch {
	case refusal.Code == resume.CodeLocked: // the holder may be this server
		problem.Message = string(refusal.Code) + ": the run is locked: another resume of it is being checked here, or a process is running it"
	case refusal.Code == resume.CodeUncertainNodes:
		problem.Message += "; repeat the request and name each of them in \"retry\""
	case strings.Contains(problem.Message, "--retry"):
		problem.Message = routeWording(problem.Message)
	case strings.Contains(problem.Message, "--terminate"):
		problem.Message += " (with --store-dir set to the store of this server)"
	}
	return problem
}

// routeWording says what the flags that a refusal names are in this route.
func routeWording(message string) string {
	if !strings.Contains(message, "--") {
		return message
	}
	return message + " (in this request, --retry, --approve and --reject are the \"retry\", \"approve\" and \"reject\" members)"
}

// unreadableRun answers for a run that cannot be read as GET /runs/{id} does;
// nil for any other error.
func unreadableRun(err error) *api.StartError {
	var schema *store.UnsupportedSchemaError
	switch {
	case errors.As(err, &schema):
		return &api.StartError{Status: http.StatusUnprocessableEntity, Code: "unsupported_schema", Message: schema.Error()}
	case errors.Is(err, errRunUnknown), errors.Is(err, store.ErrCorruptLog):
		return &api.StartError{Status: http.StatusNotFound, Code: "not_found", Message: "unknown run"}
	}
	return nil
}

// uncodedRefusal answers for what the command reports without a code. An error
// it would call internal stays one.
func uncodedRefusal(ctx context.Context, loaded loadedResume, err error) error {
	var selection *resume.SelectionError
	var usage *resumeUsageError
	var invalid *invalidResumedGraph
	var secret *heldSecretError
	var uncoded *resumeRefusedError
	var preflight *run.PreflightError
	conflict := &api.StartError{Status: http.StatusConflict, Code: resumeRefusedCode, Message: err.Error()}
	graphError := &api.StartError{Status: http.StatusUnprocessableEntity, Message: err.Error()}
	switch {
	case errors.As(err, &selection):
		return &api.StartError{Status: http.StatusBadRequest, Code: "bad_request", Message: routeWording(err.Error())}
	case errors.As(err, &usage):
		conflict.Code = usage.code
	case errors.As(err, &invalid):
		graphError.Diagnostics = maskedDiagnostics(ctx, loaded, invalid.diagnostics)
		if invalid.stored { // no correction of the file lets this run go on
			graphError.Code = resumeRefusedCode
		}
		return graphError
	case errors.As(err, &secret):
		return graphError
	case errors.As(err, &preflight):
		graphError.Message, graphError.Diagnostics = "preflight failed", preflight.Diagnostics.Diagnostics
		return graphError
	case errors.As(err, &uncoded), errors.Is(err, resume.ErrInconsistentLog):
	default:
		return err
	}
	return conflict
}

// maskedDiagnostics hides the redacted values that a diagnostic may quote from
// the graph file.
func maskedDiagnostics(ctx context.Context, loaded loadedResume, diagnostics []graph.Diagnostic) []graph.Diagnostic {
	mask := newSecretMask(ctx, loaded.graph.def, loaded.launch.redactions)
	masked := slices.Clone(diagnostics)
	for i := range masked {
		masked[i].Message, masked[i].Suggestion = mask.apply(masked[i].Message), mask.apply(masked[i].Suggestion)
		masked[i].Location.NodeID = mask.apply(masked[i].Location.NodeID)
	}
	return masked
}
