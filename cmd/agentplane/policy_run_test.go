package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"agentplane/internal/testenv"
)

// policyGraph is oneNode with a top-level policy block.
func policyGraph(t *testing.T, policy string) string {
	t.Helper()
	return graphFile(t, strings.Replace(oneNode, "inputs: {}\n", "inputs: {}\npolicy: "+policy+"\n", 1))
}

// Criterion 1: a graph without policy or secrets produces, under every runner
// mode, exactly the run document main produced (the golden is not rewritten
// here) and nothing on stderr.
func TestRunWithoutPolicyMatchesMainGoldenStream(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("golden fixtures use POSIX commands")
	}
	binary := buildGoldenBinary(t)
	want, err := os.ReadFile(filepath.Join("testdata", "golden", "chain.run.golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, extra := range [][]string{nil, {"--policy-mode", "audit"}, {"--policy-mode", "enforce"}} {
		args := append([]string{"run", filepath.Join("testdata", "golden", "chain.yaml"), "--json"}, extra...)
		stdout, stderr, exit := runGolden(t, binary, args...)
		if exit != exitOK || stderr != "" || string(normalizeGolden(stdout)) != string(want) {
			t.Fatalf("%v: exit=%d stderr=%q, document differs from main:\n%s", extra, exit, stderr, normalizeGolden(stdout))
		}
	}
}

// Requirement 4 on `run`: --policy-mode enforce makes a graph's audit policy
// enforced; a graph's enforce cannot be lowered by --policy-mode audit.
func TestRunPolicyModeFlagCannotBeLowered(t *testing.T) {
	audit := policyGraph(t, "{mode: audit, defaults: {network: off}}")
	enforce := policyGraph(t, "{mode: enforce, defaults: {network: off}}")
	for _, tc := range []struct {
		args     []string
		wantExit int
		want     string
	}{
		{[]string{"run", audit}, exitOK, "Policy mode: audit"},
		{[]string{"run", audit, "--policy-mode", "enforce"}, exitGraph, "policy_unenforceable"},
		{[]string{"run", enforce, "--policy-mode", "audit"}, exitGraph, "policy_unenforceable"},
		{[]string{"run", audit, "--policy-mode", "strict"}, exitUsage, "--policy-mode must be audit or enforce"},
	} {
		code, _, stderr := invoke(t, context.Background(), tc.args...)
		if code != tc.wantExit || !strings.Contains(stderr, tc.want) {
			t.Errorf("%v: exit=%d stderr=%q, want exit %d with %q", tc.args[2:], code, stderr, tc.wantExit, tc.want)
		}
	}
}

// Acceptance map A10: run prints the report before run_started for a graph
// with a policy, in text and watch modes, and carries it in the --json document.
func TestRunPrintsPermissionsReportBeforeStart(t *testing.T) {
	path := policyGraph(t, "{defaults: {network: off}}")
	for _, extra := range [][]string{nil, {"--watch"}} {
		code, _, stderr := invoke(t, context.Background(), append([]string{"run", path}, extra...)...)
		report, started := strings.Index(stderr, "Policy mode: audit"), strings.Index(stderr, "Run started:")
		if code != exitOK || report < 0 || started < 0 || report > started || !strings.Contains(stderr, "network      requested [off]  state=unenforceable applied=false") {
			t.Fatalf("%v: exit=%d stderr=%q", extra, code, stderr)
		}
	}
	code, stdout, _ := invoke(t, context.Background(), "run", path, "--json")
	var doc struct {
		Permissions *struct {
			Mode string `json:"mode"`
		} `json:"permissions"`
		Events []struct {
			Type string `json:"type"`
		} `json:"events"`
	}
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil || code != exitOK || doc.Permissions == nil || doc.Permissions.Mode != "audit" {
		t.Fatalf("--json: exit=%d err=%v doc=%s", code, err, stdout)
	}
	if !strings.Contains(stdout, `"type":"policy_evaluated"`) {
		t.Fatalf("--json run of a policy graph has no policy_evaluated: %s", stdout)
	}
}

// Acceptance map row 6 end to end: enforce with a Shell paths.write fails
// preflight with exit 3 and the command never starts (its marker file is absent).
//
// roadmap: F3.9-AC1
func TestRunEnforceShellPathsWriteNeverStartsProcess(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	marker := filepath.Join(t.TempDir(), "started")
	path := writeGraph(t, corpusHead+"policy: {mode: enforce}\ninputs: {}\nnodes:\n  w:\n    type: shell\n    config: {command: /bin/sh, args: [-c, 'touch \"$0\"', "+quote(marker)+"], policy: {paths: {write: [out/**]}}}\nedges: []\noutputs: {}\n")
	for _, extra := range [][]string{nil, {"--json"}} {
		code, stdout, stderr := invoke(t, context.Background(), append([]string{"run", path}, extra...)...)
		if code != exitGraph || !strings.Contains(stdout+stderr, "policy_unenforceable") || strings.Contains(stdout+stderr, "Run started") {
			t.Fatalf("%v: exit=%d stdout=%q stderr=%q", extra, code, stdout, stderr)
		}
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the node's command started although enforce preflight failed")
	}
}

// Acceptance map row 16 on the CLI: a policy graph with an echoed secret keeps
// the value out of stdout, stderr (including the report) and the store, in
// audit and in enforce mode.
func TestRunWithPolicyHoldsNoSecretValue(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh", "/usr/bin/base64")
	t.Setenv(deliveryEnvName, deliveryValue)
	node := strings.Replace(leakNode, "secret_env: {GH_TOKEN: tok}}", "secret_env: {GH_TOKEN: tok}, policy: {network: on}}", 1)
	path := writeGraph(t, secretGraphText(node))
	for _, mode := range []string{"audit", "enforce"} {
		for _, extra := range [][]string{nil, {"--json"}} {
			store := t.TempDir()
			code, stdout, stderr := invoke(t, context.Background(), append([]string{"run", path, "--store-dir", store, "--policy-mode", mode}, extra...)...)
			if code != exitOK || !strings.Contains(stdout+stderr, "tok") {
				t.Fatalf("%s %v: exit=%d stdout=%q stderr=%q", mode, extra, code, stdout, stderr)
			}
			testenv.AssertNoSecretText(t, "stdout", stdout, deliveryValue)
			testenv.AssertNoSecretText(t, "stderr", stderr, deliveryValue)
			testenv.AssertNoSecretBytes(t, store, deliveryValue)
			assertStoreHoldsRun(t, store)
		}
	}
}

// Until serve --policy-mode lands, a served run evaluates a policy in audit
// mode, like run without the flag: the sidecar composes the probe and root
// resolution, so a paths.write policy does not fail preflight.
func TestServeRunEvaluatesPolicyInAuditMode(t *testing.T) {
	path := policyGraph(t, "{defaults: {network: off, paths: {write: [out/**]}}}")
	s := startServe(t)
	code, body := s.call(t, "POST", "/runs", `{"graph_path":`+quote(path)+`}`)
	if code != http.StatusAccepted {
		t.Fatalf("serve refused an audit policy: %d %s", code, body)
	}
}
