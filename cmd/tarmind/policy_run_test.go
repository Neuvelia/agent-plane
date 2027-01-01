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

	"github.com/Neuvelia/tarmind/internal/testenv"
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
	t.Parallel()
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
	// A single file cannot be held to on any machine.
	audit := policyGraph(t, "{mode: audit, defaults: {paths: {write: [notes.txt]}}}")
	enforce := policyGraph(t, "{mode: enforce, defaults: {paths: {write: [notes.txt]}}}")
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
		if code != exitOK || report < 0 || started < 0 || report > started || !strings.Contains(stderr, "network      requested [off]  state=unobserved applied=false") {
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

// Acceptance map row 6 end to end: enforce with a Shell paths.write that no
// machine can hold (it names a file, ADR-0094) fails preflight with exit 3 and
// the command never starts (its marker file is absent).
//
// roadmap: F3.9-AC1
func TestRunEnforceShellPathsWriteNeverStartsProcess(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	marker := filepath.Join(t.TempDir(), "started")
	path := writeGraph(t, corpusHead+"policy: {mode: enforce}\ninputs: {}\nnodes:\n  w:\n    type: shell\n    config: {command: /bin/sh, args: [-c, 'touch \"$0\"', "+quote(marker)+"], policy: {paths: {write: [out.txt]}}}\nedges: []\noutputs: {}\n")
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
// audit and in enforce mode. In audit mode the node's cwd is not a Git work
// tree, so its unread scan window is recorded (scan_unobserved, #448); enforce
// mode needs a cwd it can scan.
//
// roadmap: F3.9-AC11, F3.9-AC12
func TestRunWithPolicyHoldsNoSecretValue(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh", "/usr/bin/base64")
	t.Setenv(deliveryEnvName, deliveryValue)
	for mode, cwd := range map[string]string{"audit": plainDir(t), "enforce": scanRepo(t)} {
		path := writeGraph(t, secretGraphText(leakNodeIn(cwd)))
		for _, extra := range [][]string{nil, {"--json"}} {
			store := t.TempDir()
			code, stdout, stderr := invoke(t, context.Background(), append([]string{"run", path, "--store-dir", store, "--policy-mode", mode}, extra...)...)
			if code != exitOK || !strings.Contains(stdout+stderr, "tok") || strings.Contains(stdout+stderr, "scan_unobserved") != (mode == "audit") {
				t.Fatalf("%s %v: exit=%d stdout=%q stderr=%q", mode, extra, code, stdout, stderr)
			}
			testenv.AssertNoSecretText(t, "stdout", stdout, deliveryValue)
			testenv.AssertNoSecretText(t, "stderr", stderr, deliveryValue)
			testenv.AssertNoSecretBytes(t, store, deliveryValue)
			assertStoreHoldsRun(t, store)
		}
	}
}

// leakNodeIn is leakNode with declared network and the given cwd.
func leakNodeIn(cwd string) string {
	return strings.Replace(leakNode, "secret_env: {GH_TOKEN: tok}}", "secret_env: {GH_TOKEN: tok}, cwd: "+quote(cwd)+", policy: {network: on}}", 1)
}

// Requirement 10 (#455 decision 1 = A): an enforce run refuses, before anything
// starts, a node that holds a secret where Git cannot show what it changed:
// outside Git, below the repository root, in a repository without a commit or
// in one with a submodule or an unresolved merge.
// The refusal names the remedy; nothing is stored. Audit mode runs the same node.
//
// roadmap: F3.9-AC12
func TestRunEnforceRefusesASecretItCannotScanFor(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	t.Setenv(deliveryEnvName, deliveryValue)
	below := filepath.Join(scanRepo(t), "sub")
	if err := os.Mkdir(below, 0o700); err != nil {
		t.Fatal(err)
	}
	unborn := plainDir(t)
	isolationGit(t, unborn, "init", "-q")
	for name, cwd := range map[string]string{"outside git": plainDir(t), "below the root": below, "no commit": unborn, "submodule": submoduleRepo(t), "unresolved merge": unmergedRepo(t)} {
		t.Run(name, func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "started")
			node := "  w:\n    type: shell\n    config: {command: /bin/sh, args: [-c, 'touch \"$0\"', " + quote(marker) + "], cwd: " + quote(cwd) + ", secret_env: {GH_TOKEN: tok}, policy: {network: on}}\n"
			path, store := writeGraph(t, secretGraphText(node)), t.TempDir()
			code, stdout, stderr := invoke(t, context.Background(), "run", path, "--store-dir", store, "--policy-mode", "enforce")
			for _, want := range []string{"policy_unenforceable at nodes.w.config.secret_env", "secret_policy_denied", "root of a Git work tree"} {
				if !strings.Contains(stderr, want) {
					t.Errorf("the refusal does not name %q: %s", want, stderr)
				}
			}
			if code != exitGraph || strings.Contains(stdout+stderr, "Run started") {
				t.Fatalf("exit=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
			testenv.AssertNoSecretText(t, "output", stdout+stderr, deliveryValue)
			if _, err := os.Stat(marker); err == nil {
				t.Fatal("the node started although enforce preflight failed")
			}
			if entries, _ := os.ReadDir(store); len(entries) != 0 {
				t.Fatalf("a refused run left store entries: %v", entries)
			}
			if code, _, stderr := invoke(t, context.Background(), "run", path, "--store-dir", store); code != exitOK {
				t.Fatalf("audit: exit=%d stderr=%q", code, stderr)
			}
		})
	}
}

// The runtime block of requirement 10 on the real scanner: preflight does not
// look for an untracked nested repository, whose content Git does not show, so
// the node runs and is then blocked, and no output holds the secret.
//
// roadmap: F3.9-AC11, F3.9-AC12
func TestRunEnforceBlocksASecretWhoseWindowCannotOpen(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh", "/usr/bin/base64")
	t.Setenv(deliveryEnvName, deliveryValue)
	repo := scanRepo(t)
	isolationGit(t, repo, "init", "-q", "nested")
	path, store := writeGraph(t, secretGraphText(leakNodeIn(repo))), t.TempDir()
	code, stdout, stderr := invoke(t, context.Background(), "run", path, "--store-dir", store, "--policy-mode", "enforce")
	if code != exitRun || !strings.Contains(stdout+stderr, "scan_unobserved") || !strings.Contains(stdout+stderr, "root of a Git work tree") {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	testenv.AssertNoSecretText(t, "output", stdout+stderr, deliveryValue)
	testenv.AssertNoSecretBytes(t, store, deliveryValue)
	assertStoreHoldsRun(t, store)
}

// Owner decision N3 of #376: serve --policy-mode applies to every run the
// sidecar starts and, like run, a graph can raise it and never lower it. A run
// that fails policy preflight is refused by POST /runs (422, the diagnostics)
// before any store entry exists, as a failed secret preflight is. The default
// is audit, like run's, so a paths.write policy does not fail preflight there.
func TestServePolicyModeFlagCannotBeLowered(t *testing.T) {
	audit := policyGraph(t, "{mode: audit, defaults: {network: off, paths: {write: [notes.txt]}}}")
	enforce := policyGraph(t, "{mode: enforce, defaults: {paths: {write: [notes.txt]}}}")
	for i, tc := range []struct {
		flags    []string
		graph    string
		wantCode int
	}{
		{nil, audit, http.StatusAccepted},
		{[]string{"--policy-mode", "audit"}, audit, http.StatusAccepted},
		{[]string{"--policy-mode", "enforce"}, audit, http.StatusUnprocessableEntity},
		{[]string{"--policy-mode", "audit"}, enforce, http.StatusUnprocessableEntity},
	} {
		s := startServe(t, tc.flags...)
		code, body := s.call(t, "POST", "/runs", `{"graph_path":`+quote(tc.graph)+`}`)
		if code != tc.wantCode {
			t.Fatalf("case %d %v: %d %s", i, tc.flags, code, body)
		}
		if code == http.StatusAccepted {
			continue
		}
		if !strings.Contains(body, "policy_unenforceable") {
			t.Fatalf("%v: refusal does not name policy_unenforceable: %s", tc.flags, body)
		}
		if entries, _ := os.ReadDir(s.dir); len(entries) != 0 {
			t.Fatalf("%v: a failed policy preflight left store entries: %v", tc.flags, entries)
		}
	}
}

// An invalid serve --policy-mode is a usage error, as it is for run.
func TestServeRejectsUnknownPolicyMode(t *testing.T) {
	code, _, stderr := invoke(t, context.Background(), "serve", "--policy-mode", "strict")
	if code != exitUsage || !strings.Contains(stderr, "--policy-mode must be audit or enforce") {
		t.Fatalf("exit=%d stderr=%q", code, stderr)
	}
}

// Acceptance map row 16 on serve: a policy graph with an echoed secret keeps
// the value out of every API response and the store, in audit and in enforce
// mode (serve shows no report).
//
// roadmap: F3.9-AC11
func TestServeWithPolicyHoldsNoSecretValue(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh", "/usr/bin/base64")
	t.Setenv(deliveryEnvName, deliveryValue)
	path := writeGraph(t, secretGraphText(leakNodeIn(scanRepo(t))))
	for _, mode := range []string{"audit", "enforce"} {
		s := startServe(t, "--policy-mode", mode)
		_, bodies := startSecretRun(t, s, path)
		for _, body := range bodies {
			testenv.AssertNoSecretText(t, mode+" API response", body, deliveryValue)
		}
		s.closeStdin()
		<-s.exit // the run is closed: its process record is no longer changing
		testenv.AssertNoSecretBytes(t, s.dir, deliveryValue)
	}
}

// Requirement 9 on serve: a served run that fails policy preflight in enforce
// mode is refused by POST /runs (422) naming policy_unenforceable and the
// denied grant; the node never starts, no store entry exists and the secret's
// value is in no response.
//
// roadmap: F3.9-AC11
func TestServeEnforcePreflightRefusalStartsNothingAndHoldsNoSecret(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh", "/usr/bin/env")
	t.Setenv(deliveryEnvName, deliveryValue)
	dump := filepath.Join(t.TempDir(), "dump")
	node := strings.Replace(dumpEnvNode("a", "GH_TOKEN: tok", dump), "secret_env: {GH_TOKEN: tok}}", "secret_env: {GH_TOKEN: tok}, policy: {network: on, paths: {write: [out/**]}}}", 1)
	path := writeGraph(t, secretGraphText(node))
	s := startServe(t, "--policy-mode", "enforce")
	code, body := s.call(t, "POST", "/runs", `{"graph_path":`+quote(path)+`}`)
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, "policy_unenforceable") || !strings.Contains(body, "secret_policy_denied") {
		t.Fatalf("%d %s", code, body)
	}
	testenv.AssertNoSecretText(t, "POST /runs refusal", body, deliveryValue)
	if _, err := os.Stat(dump); err == nil {
		t.Error("the node ran although policy preflight failed")
	}
	if entries, _ := os.ReadDir(s.dir); len(entries) != 0 {
		t.Fatalf("a failed policy preflight left store entries: %v", entries)
	}
}
