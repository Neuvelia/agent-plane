package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

const permissionGraph = "schema_version: 0\nid: g\ninputs: {}\noutputs: {}\nnodes:\n  a: {type: shell, config: {command: /usr/bin/true}}\nedges: []\n"

// previewRecorder is a fake PermissionsFunc that remembers what it was asked.
type previewRecorder struct {
	nodes []string
	mode  graph.PolicyMode
	err   error
}

func (p *previewRecorder) preview(ctx context.Context, def *graph.Definition, mode graph.PolicyMode) (PermissionsPreview, error) {
	p.nodes, p.mode = sortedNodeIDs(def), mode
	if err := errors.Join(p.err, ctx.Err()); err != nil {
		return PermissionsPreview{}, err
	}
	return PermissionsPreview{
		Report:   permissions.Report{Version: 1, Mode: "enforce", Nodes: []permissions.NodeReport{}},
		Blockers: []permissions.Fault{{Code: "policy_unenforceable", Node: "a", Path: "nodes.a.config.policy.network", Message: "m", Suggestion: "s"}},
		Sources:  map[string]map[string]string{"a": {"network": "node"}},
	}, nil
}

func sortedNodeIDs(def *graph.Definition) []string {
	var ids []string
	for id := range def.Nodes {
		ids = append(ids, id)
	}
	return ids
}

// grantFile writes a graph and grants it for reading.
func grantFile(t *testing.T, ts *httptest.Server, text string) string {
	t.Helper()
	path := writeGraph(t, t.TempDir(), "g.yaml", text)
	_, granted := call(t, ts, "POST", "/graphs/grants", map[string]any{"path": path, "mode": "open"})
	grant, _ := granted["grant"].(string)
	if grant == "" {
		t.Fatalf("no grant: %v", granted)
	}
	return grant
}

func TestPermissionsRouteAnswersTheGrantedFile(t *testing.T) {
	s, ts := newServer(t, nil)
	recorder := &previewRecorder{}
	s.Permissions = recorder.preview
	body := map[string]any{"grant": grantFile(t, ts, permissionGraph), "policy_mode": "enforce"}
	status, out := call(t, ts, "POST", "/graphs/permissions", body)
	raw, _ := json.Marshal(out)
	if status != http.StatusOK || out["status"] != "valid" || len(recorder.nodes) != 1 || recorder.mode != graph.PolicyModeEnforce {
		t.Fatalf("%d %s mode %q", status, raw, recorder.mode)
	}
	for _, want := range []string{`"hash":"` + hashOf([]byte(permissionGraph)) + `"`, `"report":{"mode":"enforce"`, `"sources":{"a":{"network":"node"}}`, `"code":"policy_unenforceable"`, `"path":"nodes.a.config.policy.network"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("answer lacks %s: %s", want, raw)
		}
	}
}

func TestPermissionsRouteAnswersAnInvalidGraphWithoutAReport(t *testing.T) {
	s, ts := newServer(t, nil)
	recorder := &previewRecorder{}
	s.Permissions = recorder.preview
	for name, text := range map[string]string{
		"parse error": "schema_version: 0\nid: g\ninputs: {}\noutputs: {}\nnodes: [\n",
		"diagnostics": "schema_version: 0\nid: g\ninputs: {}\noutputs: {}\nnodes:\n  a: {type: shell}\nedges:\n  - {from: ghost.outputs.x, to: a.inputs.y}\n",
	} {
		status, out := call(t, ts, "POST", "/graphs/permissions", map[string]any{"grant": grantFile(t, ts, text)})
		_, hasReport := out["report"]
		if status != http.StatusOK || out["status"] != "invalid" || hasReport || recorder.nodes != nil {
			t.Errorf("%s: %d %v", name, status, out)
		}
		if diagnostics, _ := out["diagnostics"].([]any); out["parse_error"] == nil && len(diagnostics) == 0 {
			t.Errorf("%s: no reason in %v", name, out)
		}
	}
}

// Unsaved text is refused like any unknown key: nothing it names is probed
// (ADR-0073 decision 3).
func TestPermissionsRouteRefusals(t *testing.T) {
	s, ts := newServer(t, nil)
	recorder := &previewRecorder{}
	s.Permissions = recorder.preview
	grant := grantFile(t, ts, permissionGraph)
	for _, c := range []struct {
		body   any
		status int
		code   string
	}{
		{map[string]any{}, 400, "bad_request"},
		{map[string]any{"text": permissionGraph}, 400, "bad_request"},
		{map[string]any{"grant": grant, "text": permissionGraph}, 400, "bad_request"},
		{map[string]any{"grant": grant, "path": "/tmp/g.yaml"}, 400, "bad_request"},
		{map[string]any{"grant": grant, "policy_mode": "off"}, 400, "bad_request"},
		{map[string]any{"grant": "nope"}, 404, "unknown_grant"},
		{map[string]any{"grant": grantFile(t, ts, "a\x00b")}, 422, "not_text"},
	} {
		status, out := call(t, ts, "POST", "/graphs/permissions", c.body)
		if status != c.status || errCode(out) != c.code {
			t.Errorf("%.60v: %d %v, want %d %s", c.body, status, out, c.status, c.code)
		}
	}
	if recorder.nodes != nil {
		t.Errorf("a refused request was previewed: %v", recorder.nodes)
	}
	if resp, _ := do(t, ts, "POST", "/graphs/permissions", "{}", false); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("without a token: %d", resp.StatusCode)
	}
	s.Permissions = nil
	if status, _ := call(t, ts, "POST", "/graphs/permissions", map[string]any{"grant": grant}); status != 503 {
		t.Errorf("without the port: %d", status)
	}
}

func TestPermissionsRoutePassesTheRequestContextAndAnswersNoReportWhenItFails(t *testing.T) {
	s, ts := newServer(t, nil)
	s.Permissions = (&previewRecorder{}).preview
	grant := grantFile(t, ts, permissionGraph)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	body, _ := json.Marshal(map[string]any{"grant": grant})
	request := httptest.NewRequest("POST", "/graphs/permissions", strings.NewReader(string(body))).WithContext(ctx)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	s.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusInternalServerError || strings.Contains(response.Body.String(), "report\":") {
		t.Fatalf("%d %s", response.Code, response.Body.String())
	}
}
