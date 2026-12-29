package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// agentGraph builds a graph whose Agent nodes share (or isolate) a workspace.
// Each entry is "id|workspace|isolation".
func agentGraph(nodes ...string) string {
	var b strings.Builder
	b.WriteString("schema_version: 0\nid: ws\ninputs: {}\n\nnodes:\n")
	for _, n := range nodes {
		parts := strings.Split(n, "|")
		b.WriteString("  " + parts[0] + ":\n    type: agent\n    config:\n      adapter: codex\n      task: do it\n")
		b.WriteString("      workspace: " + parts[1] + "\n")
		if parts[2] != "" {
			b.WriteString("      isolation: " + parts[2] + "\n")
		}
	}
	b.WriteString("\nedges: []\noutputs: {}\n")
	return b.String()
}

type countCalls struct {
	mu    sync.Mutex
	paths []string
}

func (c *countCalls) fn(result func(string) (WorkspaceCount, string)) WorkspaceCountFunc {
	return func(_ context.Context, ws string) (WorkspaceCount, string) {
		c.mu.Lock()
		c.paths = append(c.paths, ws)
		c.mu.Unlock()
		return result(ws)
	}
}

func counted(m, u int) func(string) (WorkspaceCount, string) {
	return func(string) (WorkspaceCount, string) { return WorkspaceCount{Modified: m, Untracked: u}, "" }
}

func validateGrant(t *testing.T, ts *httptest.Server, dir, text string) (string, map[string]any) {
	t.Helper()
	g := grantFor(t, ts, writeGraph(t, dir, "g.yaml", text), "open")
	_, raw := do(t, ts, "POST", "/graphs/validate", `{"grant":"`+g+`"}`, true)
	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	return raw, out
}

func stateOf(out map[string]any, node string) map[string]any {
	info, _ := out["node_info"].(map[string]any)
	entry, _ := info[node].(map[string]any)
	state, _ := entry["workspace_state"].(map[string]any)
	return state
}

func jsonString(t *testing.T, s string) string {
	t.Helper()
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// roadmap: F2.5e-AC1
func TestValidateReportsCountsForASharedAgentWorkspace(t *testing.T) {
	s, ts, dir := docServer(t)
	s.WorkspaceCount = (&countCalls{}).fn(counted(2, 3))
	_, out := validateGrant(t, ts, dir, agentGraph("a|"+filepath.Join(dir, "repo")+"|"))
	st := stateOf(out, "a")
	if st["status"] != "counted" || st["modified"] != float64(2) || st["untracked"] != float64(3) || st["reason"] != nil {
		t.Fatalf("state: %v", st)
	}
}

func TestValidateReportsZeroZeroForACleanWorkspaceAsCounted(t *testing.T) {
	s, ts, dir := docServer(t)
	s.WorkspaceCount = (&countCalls{}).fn(counted(0, 0))
	raw, out := validateGrant(t, ts, dir, agentGraph("a|"+filepath.Join(dir, "r")+"|none"))
	st := stateOf(out, "a")
	if st["status"] != "counted" || st["modified"] != float64(0) || st["untracked"] != float64(0) {
		t.Fatalf("state: %v", st)
	}
	if !strings.Contains(raw, `"modified":0`) {
		t.Fatalf("zero must be present, not omitted: %s", raw)
	}
}

// roadmap: F2.5e-AC1
func TestValidateReportsUnknownNeverZero(t *testing.T) {
	for _, reason := range []string{WorkspaceMissing, WorkspaceNotRepository, WorkspaceGitUnavailable, WorkspaceTimeout, WorkspaceGitFailed, WorkspaceInvalid, WorkspaceFilterDriver, WorkspaceTooLarge} {
		t.Run(reason, func(t *testing.T) {
			s, ts, dir := docServer(t)
			s.WorkspaceCount = (&countCalls{}).fn(func(string) (WorkspaceCount, string) { return WorkspaceCount{Modified: 9}, reason })
			_, out := validateGrant(t, ts, dir, agentGraph("a|"+filepath.Join(dir, "r")+"|"))
			st := stateOf(out, "a")
			if st["status"] != "unknown" || st["reason"] != reason || st["modified"] != nil || st["untracked"] != nil {
				t.Fatalf("state: %v", st)
			}
		})
	}
}

func TestValidateMapsAnUnexpectedReasonToGitFailed(t *testing.T) {
	s, ts, dir := docServer(t)
	s.WorkspaceCount = (&countCalls{}).fn(func(ws string) (WorkspaceCount, string) { return WorkspaceCount{}, "boom " + ws })
	raw, out := validateGrant(t, ts, dir, agentGraph("a|"+filepath.Join(dir, "r")+"|"))
	if st := stateOf(out, "a"); st["reason"] != WorkspaceGitFailed {
		t.Fatalf("state: %v", st)
	}
	if strings.Contains(raw, "boom") {
		t.Fatalf("an arbitrary reason text leaked: %s", raw)
	}
}

// roadmap: F2.5e-AC1
func TestValidateSkipsIsolatedAndNonAgentNodes(t *testing.T) {
	s, ts, dir := docServer(t)
	calls := &countCalls{}
	s.WorkspaceCount = calls.fn(counted(0, 0))
	text := agentGraph("iso|"+filepath.Join(dir, "iso")+"|worktree", "shared|"+filepath.Join(dir, "shared")+"|")
	text = strings.Replace(text, "\nedges: []", "  sh:\n    type: shell\n    config:\n      command: \"true\"\n\nedges: []", 1)
	_, out := validateGrant(t, ts, dir, text)
	if stateOf(out, "iso") != nil || stateOf(out, "sh") != nil {
		t.Fatalf("isolated or shell node got a state: %v", out["node_info"])
	}
	if stateOf(out, "shared") == nil {
		t.Fatal("shared node has no state")
	}
	if len(calls.paths) != 1 || calls.paths[0] != filepath.Join(dir, "shared") {
		t.Fatalf("counted %v", calls.paths)
	}
}

func TestValidateCountsADistinctWorkspaceOnce(t *testing.T) {
	s, ts, dir := docServer(t)
	shared := filepath.Join(dir, "shared")
	calls := &countCalls{}
	s.WorkspaceCount = calls.fn(counted(1, 0))
	_, out := validateGrant(t, ts, dir, agentGraph("a|"+shared+"|", "b|"+shared+"/|none", "c|"+filepath.Join(dir, "other")+"|"))
	if len(calls.paths) != 2 {
		t.Fatalf("want 2 distinct counts, got %v", calls.paths)
	}
	for _, id := range []string{"a", "b", "c"} {
		if stateOf(out, id)["modified"] != float64(1) {
			t.Fatalf("node %s: %v", id, stateOf(out, id))
		}
	}
}

// roadmap: F2.5e-AC1
func TestValidateNeverCountsWithoutAGrant(t *testing.T) {
	s, ts, dir := docServer(t)
	calls := &countCalls{}
	s.WorkspaceCount = calls.fn(counted(0, 0))
	graphText := agentGraph("a|" + filepath.Join(dir, "r") + "|")
	path := writeGraph(t, dir, "p.yaml", graphText)
	s.Validate = func(string) (string, []graph.Diagnostic, error) { return "valid", nil, nil }
	if _, raw := do(t, ts, "POST", "/graphs/validate", `{"path":`+jsonString(t, path)+`}`, true); strings.Contains(raw, "workspace_state") {
		t.Fatalf("path validation carried a state: %s", raw)
	}
	if _, raw := do(t, ts, "POST", "/graphs/validate", `{"text":`+jsonString(t, graphText)+`}`, true); strings.Contains(raw, "workspace_state") {
		t.Fatalf("text validation carried a state: %s", raw)
	}
	if resp, _ := do(t, ts, "POST", "/graphs/validate", `{"grant":"x","workspace":"/etc"}`, true); resp.StatusCode != 400 {
		t.Fatalf("unknown request field must be rejected, got %d", resp.StatusCode)
	}
	if len(calls.paths) != 0 {
		t.Fatalf("counted without a grant: %v", calls.paths)
	}
}

func TestValidateOmitsStateWithoutACounterAndFlagsABadWorkspace(t *testing.T) {
	_, ts, dir := docServer(t)
	raw, _ := validateGrant(t, ts, dir, agentGraph("a|"+filepath.Join(dir, "r")+"|"))
	if strings.Contains(raw, "workspace_state") {
		t.Fatalf("no counter configured but state present: %s", raw)
	}
	s, ts2, dir2 := docServer(t)
	calls := &countCalls{}
	s.WorkspaceCount = calls.fn(counted(0, 0))
	_, out := validateGrant(t, ts2, dir2, agentGraph("rel|relative/dir|"))
	if st := stateOf(out, "rel"); st["status"] != "unknown" || st["reason"] != WorkspaceInvalid {
		t.Fatalf("relative workspace: %v", st)
	}
	if len(calls.paths) != 0 {
		t.Fatalf("a relative workspace reached the counter: %v", calls.paths)
	}
}

// roadmap: F2.5e-AC1
func TestValidateResponseHoldsNoWorkspacePath(t *testing.T) {
	s, ts, dir := docServer(t)
	s.WorkspaceCount = (&countCalls{}).fn(counted(1, 0))
	_, out := validateGrant(t, ts, dir, agentGraph("a|"+filepath.Join(dir, "secret-project-dir")+"|"))
	raw, err := json.Marshal(stateOf(out, "a"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "secret-project-dir") || strings.Contains(string(raw), dir) {
		t.Fatalf("state carries a path: %s", raw)
	}
}

func TestValidateCountsWorkspacesInParallelWithinABudget(t *testing.T) {
	s, ts, dir := docServer(t)
	var inflight, peak atomic.Int32
	s.WorkspaceCount = func(ctx context.Context, _ string) (WorkspaceCount, string) {
		n := inflight.Add(1)
		defer inflight.Add(-1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		select {
		case <-time.After(200 * time.Millisecond):
			return WorkspaceCount{}, ""
		case <-ctx.Done():
			return WorkspaceCount{}, WorkspaceTimeout
		}
	}
	started := time.Now()
	validateGrant(t, ts, dir, agentGraph("a|"+filepath.Join(dir, "1")+"|", "b|"+filepath.Join(dir, "2")+"|", "c|"+filepath.Join(dir, "3")+"|"))
	if peak.Load() < 2 {
		t.Fatalf("workspaces were counted one after another (peak %d)", peak.Load())
	}
	if time.Since(started) > 2*time.Second {
		t.Fatalf("validate took %v", time.Since(started))
	}
}
