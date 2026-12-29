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

	"agentplane/internal/domain/graph"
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

func askPermissions(t *testing.T, s *servedAPI, text, mode string) (routePermissions, string) {
	t.Helper()
	code, body := s.call(t, "POST", "/graphs/permissions", `{"text":`+quote(text)+`,"policy_mode":`+quote(mode)+`}`)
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
	t.Setenv("AGENTPLANE_GOLDEN_TOKEN", secretValue)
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
			answer, body := askPermissions(t, s, text, "")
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
  token: {secret_ref: env/AGENTPLANE_ROUTE_TOKEN}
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
	t.Setenv("AGENTPLANE_ROUTE_TOKEN", "route-token-value")
	text := enforceBlockedGraph(t)
	path := filepath.Join(t.TempDir(), "g.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	s := startServe(t, "--policy-mode", "enforce")

	// The server's mode cannot be lowered by the request.
	answer, _ := askPermissions(t, s, text, "audit")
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

func TestPermissionsRouteRequestRaisesTheModeOfAnAuditServer(t *testing.T) {
	s := startServe(t)
	text := "schema_version: 0\nid: g\ninputs: {}\noutputs: {}\nnodes:\n  a: {type: shell, config: {command: /usr/bin/true, policy: {network: \"off\"}}}\nedges: []\n"
	audit, _ := askPermissions(t, s, text, "")
	enforce, _ := askPermissions(t, s, text, "enforce")
	if len(audit.Blockers) != 0 || !strings.Contains(string(audit.Report), `"mode":"audit"`) {
		t.Errorf("audit = %+v", audit)
	}
	if len(enforce.Blockers) == 0 || !strings.Contains(string(enforce.Report), `"mode":"enforce"`) {
		t.Errorf("enforce = %+v", enforce)
	}
}

// A cancelled probe observes nothing, so its report must not be answered.
func TestPermissionsPreviewRefusesACancelledRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	def := &graph.Definition{ID: "g", Nodes: map[string]graph.NodeDefinition{"a": {Type: "shell", Config: map[string]any{"command": "/usr/bin/true"}}}}
	if _, err := permissionsPreview(graph.PolicyModeAudit)(ctx, def, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}
