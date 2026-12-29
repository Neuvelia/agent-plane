package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// Workspace checks of the execution policy through the CLI (F3.9a T6b), with
// real Git and real Shell processes.

// writesGraphText is one graph with a Shell node whose cwd is the root of a
// Git work tree ("inside") and one whose cwd is a plain directory
// ("outside"). Each writes one file its paths.write allows and one it does not.
func writesGraphText(repo, plain string) string {
	node := func(id, cwd string) string {
		return "  " + id + ":\n    type: shell\n    config: {command: /bin/sh, args: [-c, 'mkdir -p out && echo a > out/a.txt && echo s > stray.txt'], cwd: " + quote(cwd) + ", policy: {paths: {write: [\"out/**\"]}}}\n"
	}
	return corpusHead + "inputs: {}\nnodes:\n" + node("inside", repo) + node("outside", plain) + "edges: []\noutputs: {}\n"
}

func plainDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func pathsWriteStates(t *testing.T, document cliDocument) map[string]events.PolicyPermission {
	t.Helper()
	states := map[string]events.PolicyPermission{}
	for _, e := range *document.Events {
		if e.Type != events.PolicyEvaluated {
			continue
		}
		for _, p := range e.Payload.(events.PolicyEvaluatedPayload).Permissions {
			if p.Name == events.PolicyPermissionPathsWrite {
				states[e.NodeID] = p
			}
		}
	}
	return states
}

func nodeViolations(document cliDocument, id string) []events.PolicyViolationPayload {
	var out []events.PolicyViolationPayload
	for _, e := range *document.Events {
		if e.Type == events.PolicyViolation && e.NodeID == id {
			out = append(out, e.Payload.(events.PolicyViolationPayload))
		}
	}
	return out
}

// Criterion A15: in audit mode the node whose cwd is a Git work tree root has
// paths_write detected, and its write outside the patterns is a recorded
// policy_violation over the F3.8 scan window; the run succeeds.
//
// roadmap: F3.9-AC10
func TestAuditShellOutOfScopeWriteIsDetected(t *testing.T) {
	repo, plain := scanRepo(t), plainDir(t)
	code, stdout, stderr := invoke(t, context.Background(), "run", writeGraph(t, writesGraphText(repo, plain)), "--json")
	if code != exitOK {
		t.Fatalf("exit = %d, want %d: audit blocks nothing\n%s", code, exitOK, stderr)
	}
	document := runDocument(t, stdout)
	if p := pathsWriteStates(t, document)["inside"]; p.State != events.PolicyStateDetected || p.Applied {
		t.Fatalf("inside paths_write = %+v, want detected and not applied", p)
	}
	violations := nodeViolations(document, "inside")
	if len(violations) != 1 || violations[0].Permission != events.PolicyPermissionPathsWrite || violations[0].Reason != events.PolicyReasonOutOfScopeWrite ||
		violations[0].Outcome != events.PolicyOutcomeRecorded || !slices.Equal(violations[0].Evidence, []string{"stray.txt"}) {
		t.Fatalf("inside violations = %+v, want one recorded out_of_scope_write naming only stray.txt", violations)
	}
}

// Criterion A15 and #399: detected is decided per node. In the same graph the
// node whose cwd is outside any Git work tree is unobserved in audit (nothing
// is recorded for it). In enforce mode a paths.write that names a file, which
// no machine can hold (ADR-0094), is unenforceable for both, and preflight
// starts no process.
//
// roadmap: F3.9-AC10
func TestShellPathsWriteOutsideGitIsUnobserved(t *testing.T) {
	repo, plain := scanRepo(t), plainDir(t)
	path := writeGraph(t, writesGraphText(repo, plain))
	code, stdout, stderr := invoke(t, context.Background(), "graph", "permissions", path, "--json")
	if code != exitOK || !strings.Contains(stdout, `"id":"inside","type":"shell","permissions":[{"name":"paths_write","request":"requested","value":["out/"],"state":"detected"`) ||
		!strings.Contains(stdout, `"id":"outside","type":"shell","permissions":[{"name":"paths_write","request":"requested","value":["out/"],"state":"unobserved"`) {
		t.Fatalf("graph permissions exit=%d stdout=%s stderr=%s, want inside detected and outside unobserved", code, stdout, stderr)
	}
	code, stdout, stderr = invoke(t, context.Background(), "run", path, "--json")
	if code != exitOK {
		t.Fatalf("audit exit = %d: %s", code, stderr)
	}
	document := runDocument(t, stdout)
	if p := pathsWriteStates(t, document)["outside"]; p.State != events.PolicyStateUnobserved || p.Applied {
		t.Fatalf("outside paths_write = %+v, want unobserved", p)
	}
	if got := nodeViolations(document, "outside"); len(got) != 0 {
		t.Fatalf("an unobserved node recorded %+v", got)
	}
	freshRepo, freshPlain := scanRepo(t), plainDir(t)
	code, _, stderr = invoke(t, context.Background(), "run", writeGraph(t, strings.ReplaceAll(writesGraphText(freshRepo, freshPlain), "out/**", "out/a.txt")), "--policy-mode", "enforce")
	if code != exitGraph || strings.Count(stderr, "policy_unenforceable") != 2 || !strings.Contains(stderr, `node "outside": permission paths_write cannot be enforced`) {
		t.Fatalf("enforce exit=%d stderr=%s, want both nodes policy_unenforceable at preflight", code, stderr)
	}
	for _, dir := range []string{freshRepo, freshPlain} {
		if _, err := os.Stat(filepath.Join(dir, "stray.txt")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("a process started in %s despite the preflight failure", dir)
		}
	}
}

// submoduleRepo is a scanRepo whose index holds a submodule.
func submoduleRepo(t *testing.T) string {
	t.Helper()
	repo := scanRepo(t)
	isolationGit(t, repo, "update-index", "--add", "--cacheinfo", "160000,"+isolationGit(t, repo, "rev-parse", "HEAD")+",mod")
	return repo
}

// unmergedRepo is a scanRepo whose index holds an unresolved merge of three
// versions of .gitignore.
func unmergedRepo(t *testing.T) string {
	t.Helper()
	repo := scanRepo(t)
	for _, text := range []string{"one\n", "two\n"} {
		if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		isolationGit(t, repo, "commit", "-qam", "next")
	}
	isolationGit(t, repo, "read-tree", "-m", "HEAD~1", "HEAD", "HEAD~2")
	if isolationGit(t, repo, "ls-files", "--unmerged") == "" {
		t.Fatal("the index holds no unresolved merge")
	}
	return repo
}

// Criterion A15 with the preflight rule of #455: Git evidence cannot capture an
// index with a submodule or an unresolved merge, so at such a work tree root
// paths_write is unobserved in audit mode and the run succeeds without a
// violation.
//
// roadmap: F3.9-AC10
func TestShellPathsWriteInAnUncapturableRepositoryIsUnobserved(t *testing.T) {
	for name, repo := range map[string]string{"submodule": submoduleRepo(t), "unresolved merge": unmergedRepo(t)} {
		t.Run(name, func(t *testing.T) {
			code, stdout, stderr := invoke(t, context.Background(), "run", writeGraph(t, writesGraphText(repo, plainDir(t))), "--json")
			if code != exitOK {
				t.Fatalf("exit = %d, want %d: %s", code, exitOK, stderr)
			}
			document := runDocument(t, stdout)
			if p := pathsWriteStates(t, document)["inside"]; p.State != events.PolicyStateUnobserved || p.Applied {
				t.Fatalf("paths_write = %+v, want unobserved and not applied", p)
			}
			if got := nodeViolations(document, "inside"); len(got) != 0 {
				t.Fatalf("an unobserved node recorded %+v", got)
			}
		})
	}
}

// secretWriterGraph is one Shell node holding the secret that writes it into
// leak.txt in repo, under an enforce or audit graph policy.
func secretWriterGraph(repo, mode string) string {
	return corpusHead + "secrets:\n  tok: {secret_ref: env/" + deliveryEnvName + "}\npolicy: {mode: " + mode + ", defaults: {network: on}}\ninputs: {}\nnodes:\n" +
		"  writer:\n    type: shell\n    config: {command: /bin/sh, args: [-c, 'printf %s \"$GH_TOKEN\" > leak.txt'], cwd: " + quote(repo) + ", secret_env: {GH_TOKEN: tok}}\n" +
		"edges: []\noutputs: {}\n"
}

// Criterion A4 through the CLI: enforce mode blocks a node whose
// secret_in_workspace check is red (exit 4, failure kind policy_blocked);
// audit mode records the violation and succeeds. Neither leaves the value in
// the store or the CLI output (criterion 16).
//
// roadmap: F3.9-AC9
// roadmap: F3.9-AC11
func TestRunEnforceSecretInWorkspaceBlocksNode(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	t.Setenv(deliveryEnvName, deliveryValue)
	for mode, want := range map[string]struct {
		exit    int
		outcome string
	}{"enforce": {exitRun, events.PolicyOutcomeBlocked}, "audit": {exitOK, events.PolicyOutcomeRecorded}} {
		t.Run(mode, func(t *testing.T) {
			store := t.TempDir()
			code, stdout, stderr := invoke(t, context.Background(), "run", writeGraph(t, secretWriterGraph(scanRepo(t), mode)), "--store-dir", store, "--json")
			if code != want.exit {
				t.Fatalf("exit = %d, want %d: %s", code, want.exit, stderr)
			}
			document := runDocument(t, stdout)
			violations := nodeViolations(document, "writer")
			if len(violations) != 1 || violations[0].Permission != events.PolicyPermissionSecrets || violations[0].Outcome != want.outcome || !slices.Equal(violations[0].Evidence, []string{"leak.txt"}) {
				t.Fatalf("violations = %+v, want one %s secrets violation naming leak.txt", violations, want.outcome)
			}
			if mode == "enforce" && (document.Failure == nil || document.Failure.Kind != run.FailurePolicyBlocked) {
				t.Fatalf("failure = %+v, want policy_blocked", document.Failure)
			}
			testenv.AssertNoSecretBytes(t, store, deliveryValue)
			testenv.AssertNoSecretText(t, "stdout", stdout, deliveryValue)
			testenv.AssertNoSecretText(t, "stderr", stderr, deliveryValue)
		})
	}
}

// isolatedReaderNode is a loop Shell with isolation: worktree that holds the
// secret and, while its window over its own worktree is open, waits for the
// neighbour's leak in the source checkout before it writes made.txt.
func isolatedReaderNode(source string) string {
	wait := `i=0; while [ ! -f "$0/leak.txt" ] && [ $i -lt 1000 ]; do sleep 0.01; i=$((i+1)); done; echo x > made.txt`
	return isolatedGrantedNode(source, wait)
}

// isolatedGrantedNode is a loop Shell unit iso with isolation: worktree that
// holds the secret, runs script with source as $0 and is accepted by its Gate
// when the script wrote made.txt.
func isolatedGrantedNode(source, script string) string {
	return `  iso:
    type: shell
    config: {command: /bin/sh, args: ["-c", ` + quote(script) + `, ` + quote(source) + `], isolation: worktree, secret_env: {GH_TOKEN: tok}}
    outputs: {stdout: {type: string, required: true}, exit_code: {type: number, required: true}}
    loop:
      max_attempts: 1
      gate:
        inputs: {candidate: {type: string, required: true}}
        config: {check_id: made, kind: test_command, input: candidate, command: /bin/sh, args: ["-c", "test -f made.txt"], cwd: ` + quote(source) + `, side_effects: none}
      bindings:
        - {from: candidate.outputs.stdout, to: gate.inputs.candidate}
`
}

// Owner decision 3 = A on #414: an isolated node is attributed exactly. Its
// scan window covers only its own worktree, so the neighbour that leaks the
// value into the shared source checkout while the isolated node runs is
// blocked, and the isolated node is accepted and integrated.
//
// roadmap: F3.9-AC9
func TestEnforceSecretInWorkspaceAttributesIsolatedNodeExactly(t *testing.T) {
	f := newShellIsolationFixture(t)
	t.Setenv(deliveryEnvName, deliveryValue)
	leaker := "  leaker:\n    type: shell\n    config: {command: /bin/sh, args: [-c, 'printf %s \"$GH_TOKEN\" > leak.txt'], cwd: " + quote(f.source) + ", secret_env: {GH_TOKEN: tok}}\n"
	text := "schema_version: 0\nid: isolated-secret\nunits: [iso]\nsecrets:\n  tok: {secret_ref: env/" + deliveryEnvName + "}\npolicy: {mode: enforce, defaults: {network: on}}\ninputs: {}\nnodes:\n" +
		isolatedReaderNode(f.source) + leaker + "edges: []\noutputs: {}\n"
	graphPath := filepath.Join(t.TempDir(), "graph.yaml")
	if err := os.WriteFile(graphPath, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(f.binary, "run", graphPath, "--worktree-root", f.root, "--json")
	command.Dir = f.source
	var out, errOut bytes.Buffer
	command.Stdout, command.Stderr = &out, &errOut
	var exitErr *exec.ExitError
	if err := command.Run(); !errors.As(err, &exitErr) || exitErr.ExitCode() != exitRun {
		t.Fatalf("run err = %v, want exit %d\n%s\n%s", err, exitRun, &out, &errOut)
	}
	document := runDocument(t, out.String())
	if got := nodeViolations(document, "leaker"); len(got) != 1 || got[0].Outcome != events.PolicyOutcomeBlocked {
		t.Fatalf("leaker violations = %+v, want one blocked", got)
	}
	if got := nodeViolations(document, "iso"); len(got) != 0 {
		t.Fatalf("the isolated node was attributed the neighbour's leak: %+v", got)
	}
	var scans []string
	for _, e := range *document.Events {
		if check, ok := e.Payload.(events.GateCheckPayload); ok && e.NodeID == "iso" && check.Kind == events.CheckSecretInWorkspace {
			scans = append(scans, check.Reason)
		}
	}
	if !slices.Equal(scans, []string{"no_secret_in_changed_files"}) {
		t.Fatalf("iso scans = %v, want one observed, clean worktree", scans)
	}
	states := map[string]cliNode{}
	for _, node := range *document.Nodes {
		states[node.NodeID] = node
	}
	if states["leaker"].FailureKind != run.FailurePolicyBlocked || states["iso"].Status != run.NodeSucceeded {
		t.Fatalf("nodes = %+v, want leaker policy_blocked and iso succeeded", states)
	}
	testenv.AssertNoSecretText(t, "stdout", out.String(), deliveryValue)
}

// Requirement 16 for an isolated unit: an enforce-mode secret block in the
// node's own worktree accepts no output, publishes no Return Envelope and
// integrates nothing, although the node's Gate accepted the attempt; the
// source checkout stays clean.
//
// roadmap: F3.9-AC9
func TestEnforceSecretBlockedIsolatedUnitIsNotIntegrated(t *testing.T) {
	f := newShellIsolationFixture(t)
	t.Setenv(deliveryEnvName, deliveryValue)
	node := isolatedGrantedNode(f.source, `printf %s "$GH_TOKEN" > leak.txt; echo x > made.txt`)
	text := "schema_version: 0\nid: isolated-leak\nunits: [iso]\nsecrets:\n  tok: {secret_ref: env/" + deliveryEnvName + "}\npolicy: {mode: enforce, defaults: {network: on}}\ninputs: {}\nnodes:\n" +
		node + "edges: []\noutputs: {}\n"
	graphPath := filepath.Join(t.TempDir(), "graph.yaml")
	if err := os.WriteFile(graphPath, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(f.binary, "run", graphPath, "--worktree-root", f.root, "--json")
	command.Dir = f.source
	var out, errOut bytes.Buffer
	command.Stdout, command.Stderr = &out, &errOut
	var exitErr *exec.ExitError
	if err := command.Run(); !errors.As(err, &exitErr) || exitErr.ExitCode() != exitRun {
		t.Fatalf("run err = %v, want exit %d\n%s\n%s", err, exitRun, &out, &errOut)
	}
	document := runDocument(t, out.String())
	if got := nodeViolations(document, "iso"); len(got) != 1 || got[0].Outcome != events.PolicyOutcomeBlocked || !slices.Equal(got[0].Evidence, []string{"leak.txt"}) {
		t.Fatalf("iso violations = %+v, want one blocked naming leak.txt", got)
	}
	if document.Failure == nil || document.Failure.Kind != run.FailurePolicyBlocked {
		t.Fatalf("failure = %+v, want policy_blocked", document.Failure)
	}
	for _, e := range *document.Events {
		if e.NodeID == "iso" && (e.Type == events.WorkspaceIntegrated || e.Type == events.ReturnEnvelope) {
			t.Fatalf("a blocked unit recorded %s", e.Type)
		}
	}
	if status := isolationGit(t, f.source, "status", "--porcelain"); status != "" {
		t.Fatalf("source checkout changed: %s", status)
	}
	testenv.AssertNoSecretText(t, "stdout", out.String(), deliveryValue)
	testenv.AssertNoSecretText(t, "stderr", errOut.String(), deliveryValue)
}
