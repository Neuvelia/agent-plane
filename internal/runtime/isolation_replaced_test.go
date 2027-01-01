package runtime_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/shell"
)

// replacements are the ways a process in <worktree>/sub/dir can lead later
// steps to the source checkout (#425). SRC stands for the source root. Each
// script moves the original aside and deletes nothing; replacement never runs
// one in the source itself.
var replacements = map[string]string{
	"directory": `mv ../dir ../moved && ln -s 'SRC/sub/dir' ../dir`,
	"parent":    `cd ../.. && mv sub moved && ln -s 'SRC/sub' sub`,
	"root":      `cd ../.. && root=$(pwd -P) && mv "$root" "$root.moved" && ln -s 'SRC' "$root"`,
	"git file":  `cd ../.. && echo 'gitdir: SRC/.git' >.git`,
}

func replacement(kind, src string) string {
	swap := strings.ReplaceAll(replacements[kind], "SRC", src)
	return `case "$(pwd -P)" in '` + src + `'*) ;; *) (` + swap + `) || exit 9;; esac; `
}

func eachReplacement(t *testing.T, test func(t *testing.T, kind, src string)) {
	t.Helper()
	for kind := range replacements {
		t.Run(kind, func(t *testing.T) { test(t, kind, preciousSource(t)) })
	}
}

// preciousSource is a repository with the tracked directory sub/dir/precious
// and an untracked file that nobody but the user may stage.
func preciousSource(t *testing.T) string {
	t.Helper()
	return addPrecious(t, shellRepo(t))
}

func addPrecious(t *testing.T, src string) string {
	t.Helper()
	precious := filepath.Join(src, "sub", "dir", "precious")
	if err := os.MkdirAll(precious, 0o755); err != nil {
		t.Fatal(err)
	}
	isoWrite(t, precious, "f", "keep me\n")
	isoGit(t, src, "add", ".")
	isoGit(t, src, "commit", "-q", "-m", "precious")
	isoWrite(t, src, "untracked.txt", "mine\n")
	return src
}

// replacingAgent runs script in sub/dir of its worktree and then succeeds.
func replacingAgent(t *testing.T, script string) *loopAdapter {
	t.Helper()
	a, _ := editAdapter(t, func(t *testing.T, in agent.AgentExecutionInput, _ int) bool {
		runIn(t, filepath.Join(in.Workspace, "sub", "dir"), script)
		return true
	})
	return a
}

func runIn(t *testing.T, dir, script string) {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("script: %v: %s", err, out)
	}
}

func runWith(t *testing.T, d *graph.Definition, e runtime.Executor, options runtime.Options) run.Result {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	result, err := runtime.Run(ctx, d, nil, e, options)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// requireReplacedFailure asserts the operational error of node a: it names the
// node and the key, is not a verdict, was not retried and delivered nothing.
func requireReplacedFailure(t *testing.T, result run.Result, key string, attempts int) {
	t.Helper()
	failure := result.Failure
	if failure == nil || failure.NodeID != "a" || failure.Kind != run.FailureExecutor {
		t.Fatalf("failure %+v, want an executor failure of node a", failure)
	}
	if text := failure.Err.Error(); !strings.Contains(text, `node "a": `+key+" no longer leads to its directory") {
		t.Fatalf("error %q does not name node a and %s", text, key)
	}
	if got := len(eventsOf(result, events.AttemptStarted)); got != attempts {
		t.Fatalf("%d attempts, want %d", got, attempts)
	}
	coded := func(e events.Event) bool {
		return e.NodeID == "a" && slices.Contains(e.Payload.(events.NodeFinishedPayload).DiagnosticCodes, "E_WORKSPACE_REPLACED")
	}
	if !slices.ContainsFunc(eventsOf(result, events.NodeFinished), coded) {
		t.Fatal("node_finished of node a has no replacement code")
	}
	for _, unit := range result.Isolation.Units {
		if unit.NodeID == "a" {
			t.Fatalf("node a delivered %+v", unit)
		}
	}
}

func requireSourceUntouched(t *testing.T, src, before string, result run.Result) {
	t.Helper()
	if after := sourceFingerprint(t, src); after != before {
		t.Fatalf("the source checkout changed:\n%s\n---\n%s", before, after)
	}
	if reported := eventsOf(result, events.SourceWorkspaceChanged); len(reported) != 0 {
		t.Fatalf("the source guard reported %+v", reported)
	}
}

// The Gate would pass in the source checkout: a green check here is the false
// evidence of #425. The diff of the attempt would show the source, too.
func TestIsolatedAgentThatReplacesItsDirectoryIsNeverChecked(t *testing.T) {
	eachReplacement(t, func(t *testing.T, kind, src string) {
		before := sourceFingerprint(t, src)
		d := testCommandAgent(src, filepath.Join(src, "sub", "dir"), "test -d precious")
		options := gitOptions(newGitWorkspaces(t), "")
		options.AttemptDiffs = realDiffer{}
		result := runWith(t, d, compose(replacingAgent(t, replacement(kind, src))), options)
		key := "loop.gate.config.cwd"
		if kind == "root" || kind == "git file" {
			key = "config.workspace"
		}
		requireReplacedFailure(t, result, key, 1)
		if checks, diffs := eventsOf(result, events.GateCheck), eventsOf(result, events.AttemptDiff); len(checks)+len(diffs) != 0 {
			t.Fatalf("%d checks and %d diffs of a replaced directory", len(checks), len(diffs))
		}
		if retained := result.Isolation.Retained; len(retained) != 1 || retained[0].Reason != "error" {
			t.Fatalf("retained %+v", retained)
		}
		requireSourceUntouched(t, src, before, result)
	})
}

// The first attempt is rejected by a Gate that replaces the directory; the
// second one deletes "precious" wherever it runs.
//
// roadmap: F3.1c-AC6
func TestIsolatedShellNeverStartsAnAttemptInAReplacedDirectory(t *testing.T) {
	eachReplacement(t, func(t *testing.T, kind, src string) {
		before := sourceFingerprint(t, src)
		cwd := filepath.Join(src, "sub", "dir")
		script := `if [ "$TARMIND_ATTEMPT" = 2 ]; then rm -rf precious; fi` + accept
		node := withTestCommand(isolatedShell(cwd, script, 2), cwd, replacement(kind, src)+"exit 1")
		result := runShells(t, shellUnits(map[string]graph.NodeDefinition{"a": node}), "")
		if _, err := os.Stat(filepath.Join(cwd, "precious", "f")); err != nil {
			t.Fatalf("the second attempt ran in the source checkout: %v", err)
		}
		requireReplacedFailure(t, result, "config.cwd", 2)
		requireSourceUntouched(t, src, before, result)
	})
}

// A Shell producer that replaces the directory itself is stopped before its
// Gate, so the red verdict that would allow a retry never exists.
func TestIsolatedShellThatReplacesItsDirectoryIsNotRetried(t *testing.T) {
	eachReplacement(t, func(t *testing.T, kind, src string) {
		before := sourceFingerprint(t, src)
		script := `if [ "$TARMIND_ATTEMPT" = 2 ]; then rm -rf precious; fi; ` + replacement(kind, src) + `printf '{"ok":false}'`
		node := isolatedShell(filepath.Join(src, "sub", "dir"), script, 2)
		result := runShells(t, shellUnits(map[string]graph.NodeDefinition{"a": node}), "")
		requireReplacedFailure(t, result, "config.cwd", 1)
		if checks := eventsOf(result, events.GateCheck); len(checks) != 0 {
			t.Fatalf("%d checks", len(checks))
		}
		requireSourceUntouched(t, src, before, result)
	})
}

// A green Gate that replaced the directory: the snapshot would stage the
// user's files in the source index.
//
// roadmap: F3.1-AC2
func TestIsolatedUnitIsNotSnapshottedFromAReplacedDirectory(t *testing.T) {
	eachReplacement(t, func(t *testing.T, kind, src string) {
		before := sourceFingerprint(t, src)
		cwd := filepath.Join(src, "sub", "dir")
		node := withTestCommand(isolatedShell(cwd, "true"+accept, 1), cwd, replacement(kind, src)+"exit 0")
		result := runShells(t, shellUnits(map[string]graph.NodeDefinition{"a": node}), "")
		requireReplacedFailure(t, result, "config.cwd", 1)
		if refs := isoGit(t, src, "for-each-ref", "refs/tarmind"); refs != "" {
			t.Fatalf("refs %s", refs)
		}
		requireSourceUntouched(t, src, before, result)
	})
}

// Cleanup of a replaced root deletes neither the source nor the moved files; it
// is reported and does not change the failure.
func TestIsolatedReplacedRootIsNotDeletedThrough(t *testing.T) {
	src := preciousSource(t)
	before := sourceFingerprint(t, src)
	node := isolatedShell(filepath.Join(src, "sub", "dir"), replacement("root", src)+"true"+accept, 1)
	result := runShells(t, shellUnits(map[string]graph.NodeDefinition{"a": node}), runtime.RetainNever)
	requireReplacedFailure(t, result, "config.cwd", 1)
	released := firstEvent(t, result, events.WorkspaceReleased).Payload.(events.WorkspaceReleasedPayload)
	if released.Reason != events.ReleaseCleanupError || released.CleanupError != "remove_failed" {
		t.Fatalf("released %+v", released)
	}
	if got := isoRead(t, filepath.Join(released.Path+".moved", "sub", "dir", "precious"), "f"); got != "keep me\n" {
		t.Fatalf("moved file = %q", got)
	}
	requireSourceUntouched(t, src, before, result)
}

// The failure of one unit leaves its accepted parallel sibling alone.
func TestIsolatedReplacedDirectoryDoesNotAffectASibling(t *testing.T) {
	src := preciousSource(t)
	cwd := filepath.Join(src, "sub", "dir")
	meetA, meetB := rendezvous(t)
	d := shellUnits(map[string]graph.NodeDefinition{
		"a": isolatedShell(cwd, meetA+replacement("directory", src)+"true"+accept, 1),
		"b": isolatedShell(cwd, meetB+"echo b >made.txt"+accept, 1),
	})
	result := runShells(t, d, "")
	requireReplacedFailure(t, result, "config.cwd", 2) // one attempt of each unit
	if got := isoGit(t, src, "show", result.Isolation.IntegratedRef+":sub/dir/made.txt"); got != "b" {
		t.Fatalf("integrated sibling file %q", got)
	}
}

// A replaced directory ends a ladder; the next tier would run in it.
func TestIsolatedReplacedDirectoryDoesNotEscalateToTheNextTier(t *testing.T) {
	src := preciousSource(t)
	d := testCommandAgent(src, filepath.Join(src, "sub", "dir"), "exit 1")
	n := d.Nodes["a"]
	delete(n.Config, "adapter")
	n.Loop.MaxAttempts = 2
	n.Loop.Tiers = []graph.LoopTier{{Adapter: "cheap", Attempts: 1}, {Adapter: "strong", Attempts: 1}}
	l := newLadder()
	l.cheap.produce = replacingAgent(t, replacement("directory", src)).produce
	result := runWith(t, d, l.executor, gitOptions(newGitWorkspaces(t), ""))
	requireReplacedFailure(t, result, "loop.gate.config.cwd", 1)
	if len(l.strong.calls) != 0 {
		t.Fatal("the next tier ran")
	}
}

// Cancellation wins over the replacement: the node is cancelled, not failed.
func TestIsolatedReplacedDirectoryOfACancelledRunIsCancelled(t *testing.T) {
	src := preciousSource(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, _ := editAdapter(t, func(t *testing.T, in agent.AgentExecutionInput, _ int) bool {
		runIn(t, filepath.Join(in.Workspace, "sub", "dir"), replacement("directory", src))
		cancel()
		return true
	})
	d := testCommandAgent(src, filepath.Join(src, "sub", "dir"), "true")
	result, err := runtime.Run(ctx, d, nil, compose(a), gitOptions(newGitWorkspaces(t), ""))
	if err != nil {
		t.Fatal(err)
	}
	if node := nodeResult(result, "a"); result.State != run.RunCancelled || node.State != run.NodeCancelled || node.Failure != nil {
		t.Fatalf("run %s, node %+v", result.State, node)
	}
}

// Links that are not a mapped directory, and a mapped directory that is gone or
// recreated, are ordinary changes of a unit and are delivered as before.
func TestIsolatedUnitMayLinkAndDeleteElsewhere(t *testing.T) {
	for name, tc := range map[string]struct{ script, path, want string }{
		"link beside the directory": {`ln -s 'SRC/sub/dir' ../link`, "sub/link", "SRC/sub/dir"},
		"link inside the directory": {`ln -s precious link`, "sub/dir/link", "precious"},
		"deleted directory":         {`rm -rf ../dir && echo gone >../note`, "sub/note", "gone"},
		"recreated directory":       {`rm -rf ../dir && mkdir ../dir && echo new >../dir/note`, "sub/dir/note", "new"},
		"directory made a file":     {`rm -rf ../dir && echo file >../dir`, "sub/dir", "file"},
	} {
		t.Run(name, func(t *testing.T) {
			src := preciousSource(t)
			before := sourceFingerprint(t, src)
			script := "(" + strings.ReplaceAll(tc.script, "SRC", src) + ") || exit 9" + accept
			node := isolatedShell(filepath.Join(src, "sub", "dir"), script, 1)
			result := runShells(t, shellUnits(map[string]graph.NodeDefinition{"a": node}), "")
			iso := requireSucceeded(t, result)
			if got, want := isoGit(t, src, "show", iso.IntegratedRef+":"+tc.path), strings.ReplaceAll(tc.want, "SRC", src); got != want {
				t.Fatalf("integrated %s = %q, want %q", tc.path, got, want)
			}
			requireSourceUntouched(t, src, before, result)
		})
	}
}

// The scan of a granted node would read the source through a replaced root; it
// reports that nothing was observed instead.
func TestIsolatedReplacedRootIsNotScannedForSecrets(t *testing.T) {
	src := preciousSource(t)
	d := shellUnits(map[string]graph.NodeDefinition{"a": isolatedShell(filepath.Join(src, "sub", "dir"), replacement("root", src)+"true"+accept, 1)})
	d.Secrets = map[string]graph.SecretDefinition{"gh_token": {SecretRef: "env/GITHUB_TOKEN"}}
	d.Nodes["a"].Config["secret_env"] = map[string]any{"GH_TOKEN": "gh_token"}
	var sink []events.Event
	options := deliveryOptions(tokenResolver{}, &sink)
	scanner := &fakeScanner{}
	options.WorkspaceScanner, options.Workspaces = scanner, newGitWorkspaces(t)
	result := runWith(t, d, shellRunner{agents: compose(newLoopAdapter())}, options)
	requireReplacedFailure(t, result, "config.cwd", 1)
	if begins, scans := scanner.counts(); begins != 1 || scans != 0 {
		t.Fatalf("begins/scans = %d/%d, want 1/0", begins, scans)
	}
	if check := onlyCheck(t, result); check.Reason != "secret_scan_unobserved" {
		t.Fatalf("scan check %+v", check)
	}
}

// A replacement often makes the producer itself fail. The error then names the
// node and the key and keeps the original failure.
func TestIsolatedProducerThatReplacesItsDirectoryAndFailsReportsBoth(t *testing.T) {
	eachReplacement(t, func(t *testing.T, kind, src string) {
		before := sourceFingerprint(t, src)
		node := isolatedShell(filepath.Join(src, "sub", "dir"), replacement(kind, src)+"exit 7", 2)
		result := runShells(t, shellUnits(map[string]graph.NodeDefinition{"a": node}), "")
		requireReplacedFailure(t, result, "config.cwd", 1)
		var original *shell.ExecutionError
		if !errors.As(result.Failure.Err, &original) || !strings.Contains(result.Failure.Err.Error(), "exit status 7") {
			t.Fatalf("the original failure is lost: %v", result.Failure.Err)
		}
		requireSourceUntouched(t, src, before, result)
	})
}

func TestIsolatedProducerFailureWithoutAReplacementIsUnchanged(t *testing.T) {
	src := preciousSource(t)
	node := isolatedShell(filepath.Join(src, "sub", "dir"), "exit 7", 2)
	result := runShells(t, shellUnits(map[string]graph.NodeDefinition{"a": node}), "")
	if _, direct := result.Failure.Err.(*shell.ExecutionError); !direct { //nolint:errorlint // proves that nothing wraps the error
		t.Fatalf("failure %T %v", result.Failure.Err, result.Failure.Err)
	}
	if got := outcomes(result); len(got) != 1 || got[0] != "execution_error" {
		t.Fatalf("outcomes %v", got)
	}
}

// Evidence of an attempt that ended before the run was cancelled stays recorded.
func TestIsolatedAgentCancelledBeforeItsGateKeepsItsEvidence(t *testing.T) {
	src := addPrecious(t, isoRepo(t))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := newLoopAdapter()
	succeed := a.produce
	a.produce = func(produceCtx context.Context, in agent.AgentExecutionInput, attempt int) (agent.AgentExecutionOutput, error) {
		cancel()
		return succeed(produceCtx, in, attempt)
	}
	d := testCommandAgent(src, filepath.Join(src, "sub", "dir"), "true")
	result, err := runtime.Run(ctx, d, nil, compose(a), gitOptions(newGitWorkspaces(t), ""))
	if err != nil {
		t.Fatal(err)
	}
	if got := len(eventsOf(result, events.NodeEvidence)); result.State != run.RunCancelled || got != 1 {
		t.Fatalf("run %s with %d node_evidence events, want one", result.State, got)
	}
}

// timingOutShell replaces its directory in the first attempt and then waits for
// the node deadline.
type timingOutShell struct {
	shellRunner
	t      *testing.T
	script string
}

func (e timingOutShell) ExecuteNodeObserved(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	if n.Type != "shell" || o.AttemptNumber != 1 {
		return e.shellRunner.ExecuteNodeObserved(ctx, id, n, in, o)
	}
	runIn(e.t, n.Config["cwd"].(string), e.script)
	<-ctx.Done()
	return nil, nil, ctx.Err()
}

func runTimingOut(t *testing.T, src string, attempts int) (run.Result, *fakeScanner) {
	t.Helper()
	node := isolatedShell(filepath.Join(src, "sub", "dir"), "rm -rf precious"+accept, attempts)
	timeout := 1
	node.TimeoutSeconds = &timeout
	node.Config["secret_env"] = map[string]any{"GH_TOKEN": "gh_token"}
	d := shellUnits(map[string]graph.NodeDefinition{"a": node})
	d.Secrets = map[string]graph.SecretDefinition{"gh_token": {SecretRef: "env/GITHUB_TOKEN"}}
	var sink []events.Event
	options := deliveryOptions(tokenResolver{}, &sink)
	scanner := &fakeScanner{}
	options.WorkspaceScanner, options.Workspaces = scanner, newGitWorkspaces(t)
	// The executor returns by itself after the deadline, however slow the script.
	options.TimeLimits = runtime.TimeLimits{SecondUnit: 20 * time.Millisecond, AbandonBound: time.Minute}
	e := timingOutShell{shellRunner{agents: compose(newLoopAdapter())}, t, replacement("root", src)}
	return runWith(t, d, e, options), scanner
}

// The retry after a timeout opens a new scan window and would start a producer:
// neither may use the replaced root.
func TestIsolatedReplacedRootIsNotUsedByTheRetryAfterATimeout(t *testing.T) {
	src := preciousSource(t)
	before := sourceFingerprint(t, src)
	result, scanner := runTimingOut(t, src, 2)
	requireReplacedFailure(t, result, "config.cwd", 2)
	if got := outcomes(result); !slices.Equal(got, []string{"timeout", "execution_error"}) {
		t.Fatalf("outcomes %v", got)
	}
	if begins, scans := scanner.counts(); begins != 1 || scans != 0 {
		t.Fatalf("begins/scans = %d/%d, want 1/0", begins, scans)
	}
	requireSourceUntouched(t, src, before, result)
}

// After the last attempt nothing else runs in the worktree, so its timeout
// stays the outcome (ADR-0028).
func TestIsolatedLastAttemptThatTimedOutStaysATimeout(t *testing.T) {
	src := preciousSource(t)
	before := sourceFingerprint(t, src)
	result, _ := runTimingOut(t, src, 1)
	if result.Failure == nil || result.Failure.Kind != run.FailureTimeout || result.Isolation == nil || len(result.Isolation.Units) != 0 {
		t.Fatalf("failure %+v", result.Failure)
	}
	requireSourceUntouched(t, src, before, result)
}
