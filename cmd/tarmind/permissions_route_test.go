package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

type routeFinding struct {
	Code string `json:"code"`
	Node string `json:"node"`
}

type routePermissions struct {
	Status   string          `json:"status"`
	Report   json.RawMessage `json:"report"`
	Blockers []routeFinding  `json:"blockers"`
}

// askPermissions grants the file for reading and asks for its permissions.
func askPermissions(t *testing.T, s *servedAPI, path, mode string) (routePermissions, string) {
	t.Helper()
	code, body := s.call(t, "POST", "/graphs/grants", `{"path":`+quote(path)+`,"mode":"open"}`)
	var granted struct {
		Grant string `json:"grant"`
	}
	if err := json.Unmarshal([]byte(body), &granted); err != nil || granted.Grant == "" {
		t.Fatalf("%d %s (%v)", code, body, err)
	}
	code, body = s.call(t, "POST", "/graphs/permissions", `{"grant":`+quote(granted.Grant)+`,"policy_mode":`+quote(mode)+`}`)
	var answer routePermissions
	if err := json.Unmarshal([]byte(body), &answer); err != nil || code != http.StatusOK || answer.Status != "valid" {
		t.Fatalf("%d %s (%v)", code, body, err)
	}
	return answer, body
}

func cliReport(t *testing.T, path string) json.RawMessage {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := runCommand(context.Background(), []string{"graph", "permissions", path, "--json"}, &stdout, &stderr); code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	var document struct {
		Permissions json.RawMessage `json:"permissions"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &document); err != nil {
		t.Fatal(err)
	}
	return document.Permissions
}

// roadmap: F3.9-AC2
// roadmap: F3.9c-AC1
func TestPermissionsRouteReportIsByteEqualToTheCLI(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("golden fixtures use POSIX commands")
	}
	const secretValue = "s3cr3t-value-for-permissions-route"
	t.Setenv("TARMIND_GOLDEN_TOKEN", secretValue)
	audit, err := os.ReadFile(filepath.Join("testdata", "golden", permissionsFixture))
	if err != nil {
		t.Fatal(err)
	}
	s := startServe(t)
	for name, text := range map[string]string{
		"audit":     string(audit),
		"enforce":   strings.Replace(string(audit), "mode: audit", "mode: enforce", 1),
		"no policy": "schema_version: 0\nid: g\ninputs: {}\noutputs: {}\nnodes:\n  a: {type: shell, config: {command: /usr/bin/true}}\nedges: []\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "g.yaml")
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			answer, body := askPermissions(t, s, path, "")
			if want := cliReport(t, path); !bytes.Equal(answer.Report, want) {
				t.Errorf("route report differs from the CLI:\n route %s\n cli   %s", answer.Report, want)
			}
			if strings.Contains(body, secretValue) {
				t.Error("the answer holds a secret value")
			}
		})
	}
}

// enforceBlockedGraph draws all three kinds of policy fault in enforce mode.
func enforceBlockedGraph(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(base, "out")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	return `schema_version: 0
id: blocked
inputs: {}
secrets:
  token: {secret_ref: env/TARMIND_ROUTE_TOKEN}
nodes:
  send:
    type: shell
    config: {command: /usr/bin/true, secret_env: {TOKEN: token}}
  write:
    type: shell
    config:
      command: /usr/bin/true
      cwd: ` + quote(base) + `
      policy: {paths: {write: ["out/**"]}, network: "off"}
edges: []
outputs: {}
`
}

// roadmap: F3.9-AC2
// roadmap: F3.9c-AC1
func TestPermissionsRouteBlockersAreThoseOfTheRunPreflight(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX commands")
	}
	t.Setenv("TARMIND_ROUTE_TOKEN", "route-token-value")
	text := enforceBlockedGraph(t)
	path := filepath.Join(t.TempDir(), "g.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	s := startServe(t, "--policy-mode", "enforce")

	// The server's mode cannot be lowered by the request.
	answer, _ := askPermissions(t, s, path, "audit")
	if !strings.Contains(string(answer.Report), `"mode":"enforce"`) {
		t.Fatalf("report = %s", answer.Report)
	}

	code, body := s.call(t, "POST", "/runs", `{"graph_path":`+quote(path)+`}`)
	var refused struct {
		Diagnostics []struct {
			Code     string `json:"code"`
			Location struct {
				NodeID string `json:"node_id"`
			} `json:"location"`
		} `json:"diagnostics"`
	}
	if err := json.Unmarshal([]byte(body), &refused); err != nil || code != http.StatusUnprocessableEntity {
		t.Fatalf("%d %s (%v)", code, body, err)
	}
	var want []routeFinding
	for _, d := range refused.Diagnostics {
		want = append(want, routeFinding{Code: d.Code, Node: d.Location.NodeID})
	}
	if len(want) == 0 || !slices.Equal(answer.Blockers, want) {
		t.Errorf("blockers = %v, preflight = %v", answer.Blockers, want)
	}
	for _, code := range []string{"policy_unenforceable", "secret_policy_denied", "policy_root_escapes"} {
		if !slices.ContainsFunc(answer.Blockers, func(f routeFinding) bool { return f.Code == code }) {
			t.Errorf("no %s among %v", code, answer.Blockers)
		}
	}
}

// The one fault of this graph is the secret whose workspace cannot be scanned.
//
// roadmap: F3.9-AC12
func TestPermissionsRoutePredictsASecretThatCannotBeScannedFor(t *testing.T) {
	s := startServe(t)
	for name, tc := range map[string]struct {
		cwd  func(*testing.T) string
		want []routeFinding
	}{
		"outside git": {plainDir, []routeFinding{{Code: "policy_unenforceable", Node: "leaker"}, {Code: "secret_policy_denied", Node: "leaker"}}},
		"repository":  {scanRepo, nil},
	} {
		t.Run(name, func(t *testing.T) {
			answer, _ := askPermissions(t, s, writeGraph(t, secretGraphText(leakNodeIn(tc.cwd(t)))), "enforce")
			if !slices.Equal(answer.Blockers, tc.want) {
				t.Errorf("blockers = %v, want %v", answer.Blockers, tc.want)
			}
		})
	}
}

func TestPermissionsRouteRequestRaisesTheModeOfAnAuditServer(t *testing.T) {
	s := startServe(t)
	path := writeGraph(t, "schema_version: 0\nid: g\ninputs: {}\noutputs: {}\nnodes:\n  a: {type: shell, config: {command: /usr/bin/true, policy: {paths: {write: [notes.txt]}}}}\nedges: []\n")
	audit, _ := askPermissions(t, s, path, "")
	enforce, _ := askPermissions(t, s, path, "enforce")
	if len(audit.Blockers) != 0 || !strings.Contains(string(audit.Report), `"mode":"audit"`) {
		t.Errorf("audit = %+v", audit)
	}
	if len(enforce.Blockers) == 0 || !strings.Contains(string(enforce.Report), `"mode":"enforce"`) {
		t.Errorf("enforce = %+v", enforce)
	}
}

// An audit run records a paths.write it cannot hold to its root as
// unenforceable; the route and `graph permissions` say the same, for a link that
// leaves the root and for a dangling one.
//
// roadmap: F3.9-AC2
func TestPermissionsRouteStatesAreThoseOfAnAuditRun(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX commands")
	}
	repo := scanRepo(t)
	for name, target := range map[string]string{"leaving": plainDir(t), "dangling": filepath.Join(plainDir(t), "missing")} {
		if err := os.Symlink(target, filepath.Join(repo, name)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	node := func(id string) string {
		return "  " + id + ": {type: shell, config: {command: /usr/bin/true, cwd: " + quote(repo) + ", policy: {paths: {write: [\"" + id + "/**\"]}}}}\n"
	}
	path := writeGraph(t, corpusHead+"inputs: {}\nnodes:\n"+node("leaving")+node("dangling")+node("inside")+"edges: []\noutputs: {}\n")

	code, stdout, stderr := invoke(t, context.Background(), "run", path, "--json")
	if code != exitOK {
		t.Fatalf("exit = %d: %s", code, stderr)
	}
	ran := pathsWriteStates(t, runDocument(t, stdout))
	answer, _ := askPermissions(t, startServe(t), path, "")
	var report permissions.Report
	if err := json.Unmarshal(answer.Report, &report); err != nil {
		t.Fatal(err)
	}
	for _, n := range report.Nodes {
		for _, p := range n.Permissions {
			if p.Name == events.PolicyPermissionPathsWrite && (p.State != ran[n.ID].State || p.Applied != ran[n.ID].Applied) {
				t.Errorf("%s: route %s/%v, run %s/%v", n.ID, p.State, p.Applied, ran[n.ID].State, ran[n.ID].Applied)
			}
		}
		if n.ID != "inside" && (len(n.Warnings) == 0 || ran[n.ID].State != events.PolicyStateUnenforceable) {
			t.Errorf("%s: warnings %v, run state %s", n.ID, n.Warnings, ran[n.ID].State)
		}
	}
	if !bytes.Equal(answer.Report, cliReport(t, path)) {
		t.Errorf("route report differs from the CLI: %s", answer.Report)
	}
}

// hungWorkTrees answers only once the context ends, as a stuck Git would.
type hungWorkTrees struct{}

func (hungWorkTrees) WorkTreeRoot(ctx context.Context, _ string) bool {
	<-ctx.Done()
	return false
}

func TestPermissionsWorkTreeStepEndsAtItsBudget(t *testing.T) {
	def := &graph.Definition{ID: "g", Nodes: map[string]graph.NodeDefinition{"a": {Type: "shell", Config: map[string]any{"command": "/usr/bin/true"}}}}
	if observed := observeWorkTreesWithin(context.Background(), time.Millisecond, def, hungWorkTrees{}); observed["a"] {
		t.Fatalf("observed = %v, want the node unobserved", observed)
	}
}

// A cancelled probe observes nothing, so its report must not be answered.
func TestPermissionsPreviewRefusesACancelledRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	def := &graph.Definition{ID: "g", Nodes: map[string]graph.NodeDefinition{"a": {Type: "shell", Config: map[string]any{"command": "/usr/bin/true"}}}}
	if _, err := permissionsPreview(graph.PolicyModeAudit, newGitChecks())(ctx, def, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}
