package api

import (
	"context"
	"net/http"

	"agentplane/internal/adapter/yamlgraph"
	"agentplane/internal/app/permissions"
	"agentplane/internal/domain/graph"
)

// Requested permissions of a graph (F3.9c, ADR-0039): read-only, no write
// trust, no run and no event.

// PermissionsPreview is what a run of a graph started by this server would
// request and what would stop it.
type PermissionsPreview struct {
	// Report is the F3.9 report, the one `graph permissions --json` prints.
	Report permissions.Report
	// Blockers are the policy faults the run preflight would refuse with.
	Blockers []permissions.Fault
	// Sources names, per node and permission, where the request comes from.
	Sources map[string]map[string]string
}

// PermissionsFunc previews a definition that validation accepted. requested
// may raise the server's policy mode and never lowers it; it may be empty.
type PermissionsFunc func(ctx context.Context, def *graph.Definition, requested graph.PolicyMode) (PermissionsPreview, error)

type permissionsBody struct {
	Text       *string `json:"text"`
	Grant      string  `json:"grant"`
	PolicyMode string  `json:"policy_mode"`
}

type blockerDTO struct {
	Code       string `json:"code"`
	Node       string `json:"node"`
	Path       string `json:"path"`
	Message    string `json:"message"`
	Suggestion string `json:"suggestion"`
}

func (b permissionsBody) problem() string {
	if (b.Text != nil) == (b.Grant != "") {
		return "exactly one of text and grant is required"
	}
	switch graph.PolicyMode(b.PolicyMode) {
	case "", graph.PolicyModeAudit, graph.PolicyModeEnforce:
		return ""
	}
	return "policy_mode must be audit or enforce"
}

func (s *Server) graphPermissions(w http.ResponseWriter, r *http.Request) {
	var body permissionsBody
	if !readJSONLimit(w, r, &body, docBodyLimit) {
		return
	}
	if problem := body.problem(); problem != "" {
		writeError(w, http.StatusBadRequest, "bad_request", problem)
		return
	}
	if s.Permissions == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "the permissions report is not available")
		return
	}
	text, ok := s.submittedText(w, body.Text, body.Grant)
	if !ok {
		return
	}
	s.answerPermissions(w, r, text, graph.PolicyMode(body.PolicyMode))
}

// answerPermissions answers an invalid graph with its diagnostics and no part
// of a report.
func (s *Server) answerPermissions(w http.ResponseWriter, r *http.Request, text []byte, mode graph.PolicyMode) {
	out := map[string]any{"diagnostics": []diagnosticDTO{}}
	def, err := yamlgraph.Parse(text)
	if err != nil {
		describeParseError(out, text, err)
		writeJSON(w, http.StatusOK, out)
		return
	}
	diags := s.diagnostics(def)
	out["diagnostics"] = withLines(text, diags)
	if (graph.ValidationResult{Diagnostics: diags}).HasErrors() {
		out["status"] = "invalid"
		writeJSON(w, http.StatusOK, out)
		return
	}
	preview, err := s.Permissions(r.Context(), def, mode)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "permissions", "the permissions report could not be built")
		return
	}
	out["status"], out["report"], out["sources"] = "valid", preview.Report, preview.Sources
	out["blockers"] = toBlockerDTOs(preview.Blockers)
	writeJSON(w, http.StatusOK, out)
}

func toBlockerDTOs(faults []permissions.Fault) []blockerDTO {
	out := make([]blockerDTO, 0, len(faults))
	for _, f := range faults {
		out = append(out, blockerDTO{Code: f.Code, Node: f.Node, Path: f.Path, Message: f.Message, Suggestion: f.Suggestion})
	}
	return out
}
