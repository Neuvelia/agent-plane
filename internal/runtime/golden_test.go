package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/gate"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/testenv"
	"github.com/Neuvelia/tarmind/internal/worktree"
)

// F1.4c, ADR-0067 decision 4: the golden proof of a loop check.

func (g *gitWorkspaces) PreflightGolden(ctx context.Context, directory string) (runtime.WorkspaceSource, error) {
	src, err := worktree.PreflightGolden(ctx, directory, g.root)
	if err != nil {
		return runtime.WorkspaceSource{}, err
	}
	if g.mgr == nil {
		if g.mgr, err = worktree.NewManager(g.root); err != nil {
			return runtime.WorkspaceSource{}, err
		}
	}
	return runtime.WorkspaceSource{Root: src.Root, BaseSHA: src.BaseSHA, LineEndings: src.LineEndings}, nil
}

func (g *gitWorkspaces) ApplyPatch(ctx context.Context, w runtime.Workspace, patch string) error {
	return g.mgr.ApplyPatch(ctx, w.(gitHandle).h, patch)
}

const goldenDone = "diff --git a/done b/done\nnew file mode 100644\n--- /dev/null\n+++ b/done\n@@ -0,0 +1 @@\n+patch-content\n"

func goldenPatch(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	isoWrite(t, dir, "golden.diff", content)
	return filepath.Join(dir, "golden.diff")
}

// goldenAgent is an Agent loop in src with a golden patch.
func goldenAgent(src, script, patch string) *graph.Definition {
	d := agentBaseline(src, script, 2)
	node := d.Nodes["work"]
	node.Config["workspace"] = src
	node.Loop.Baseline.GoldenPatch = patch
	return d
}

func goldenOptions(w runtime.WorkspaceManager) runtime.Options {
	options := loopOptions()
	options.Workspaces = w
	return options
}

// requireNoTrace proves that the source is as before and no worktree is left.
func requireNoTrace(t *testing.T, src, before string, w *gitWorkspaces) {
	t.Helper()
	if after := sourceFingerprint(t, src); after != before {
		t.Fatalf("the source checkout changed:\n%s\n---\n%s", before, after)
	}
	if list := isoGit(t, src, "worktree", "list"); strings.Contains(list, "\n") {
		t.Fatalf("worktrees left:\n%s", list)
	}
	if left, err := os.ReadDir(w.root); err != nil || len(left) != 0 {
		t.Fatalf("directories left: %v (%v)", left, err)
	}
}

// roadmap: F1.4c-AC4
func TestGoldenPatchThatTurnsTheCheckGreenLetsAttemptOneRun(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "a golden proof")
	src := isoRepo(t)
	isoWrite(t, src, "a.txt", "uncommitted\n") // the proof is about HEAD
	before, w := sourceFingerprint(t, src), newGitWorkspaces(t)
	a := newLoopAdapter()
	d := goldenAgent(src, "test -f done", goldenPatch(t, goldenDone))
	result := runBaselined(t, context.Background(), d, compose(a), goldenOptions(w))
	// The fake producer changes nothing, so its own checks stay red.
	if len(a.calls) != 2 || result.Failure == nil || result.Failure.Kind != run.FailureNeedsIntervention {
		t.Fatalf("producer starts %d, failure %+v", len(a.calls), result.Failure)
	}
	p := onlyBaseline(t, result)
	if p.Classification != events.BaselineRed || result.Isolation != nil {
		t.Fatalf("baseline %+v, isolation %+v", p, result.Isolation)
	}
	if g := p.Golden; g == nil || g.Classification != events.GoldenGreen || g.Reason != "" || *g.ExitCode != 0 || g.Check.Verdict != events.CheckGreen {
		t.Fatalf("golden %+v", p.Golden)
	}
	requireNoTrace(t, src, before, w)
}

// requireGoldenFact proves what baseline_check holds of a proof that stopped the
// node: its own result, without the patch or the path of its file.
func requireGoldenFact(t *testing.T, p events.BaselineCheckPayload, kind run.FailureKind, patch string) {
	t.Helper()
	g := p.Golden
	if g == nil || string(g.Classification) != string(kind) || (g.Check != nil) != (kind == run.FailureCheckUnproven) {
		t.Fatalf("golden %+v, want %s", g, kind)
	}
	if p.Reason != "" || *p.ExitCode == 0 || strings.Contains(g.Reason, filepath.Dir(patch)) || strings.Contains(g.Reason, "patch-content") {
		t.Fatalf("baseline %+v, golden reason %q", p, g.Reason)
	}
}

// requireRedWithoutGolden proves that the observed red baseline stays in the
// trace when the proof gave no answer.
func requireRedWithoutGolden(t *testing.T, result run.Result) {
	t.Helper()
	if p := onlyBaseline(t, result); p.Classification != events.BaselineRed || p.Check == nil || p.Golden != nil {
		t.Fatalf("baseline %+v", p)
	}
}

// roadmap: F1.4c-AC4
func TestGoldenProofThatFailsStopsTheLoopWithoutStartingTheProducer(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "a golden proof")
	missing := filepath.Join(t.TempDir(), "none.diff")
	for name, tc := range map[string]struct {
		script, patch string
		kind          run.FailureKind
		mention       string
	}{
		"the check stays red":        {"test -f done && echo still >&2; exit 3", goldenPatch(t, goldenDone), run.FailureCheckUnproven, "check exited 3: still"},
		"the check breaks":           {"test -f done && exit 127; exit 1", goldenPatch(t, goldenDone), run.FailureCheckUnproven, "check exited 127"},
		"the patch does not apply":   {"test -f done", goldenPatch(t, "--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-patch-content\n+x\n"), run.FailureGoldenBroken, "could not apply"},
		"the patch file is missing":  {"test -f done", missing, run.FailureGoldenBroken, missing},
		"the patch file is no patch": {"test -f done", goldenPatch(t, "patch-content"), run.FailureGoldenBroken, "golden.diff"},
	} {
		t.Run(name, func(t *testing.T) {
			src := isoRepo(t)
			before, w := sourceFingerprint(t, src), newGitWorkspaces(t)
			a := newLoopAdapter()
			result := runBaselined(t, context.Background(), goldenAgent(src, tc.script, tc.patch), compose(a), goldenOptions(w))
			requireStopped(t, result, "work", tc.kind)
			if p := onlyBaseline(t, result); len(a.calls) != 0 || p.Classification != events.BaselineRed {
				t.Fatalf("producer starts %d, baseline %+v", len(a.calls), p)
			}
			if text := result.Failure.Err.Error(); !strings.Contains(text, tc.mention) || strings.Contains(text, "patch-content") {
				t.Fatalf("failure text %q, want %q and no content of the patch", text, tc.mention)
			}
			requireGoldenFact(t, onlyBaseline(t, result), tc.kind, tc.patch)
			if finished := eventsOf(result, events.NodeFinished)[0].Payload.(events.NodeFinishedPayload); finished.FailureKind != string(tc.kind) {
				t.Fatalf("node_finished %+v", finished)
			}
			requireNoTrace(t, src, before, w)
		})
	}
}

// A baseline that already stops the node needs no proof.
func TestGoldenProofRunsOnlyAfterARedBaseline(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "a golden proof")
	missing := filepath.Join(t.TempDir(), "none.diff")
	for script, kind := range map[string]run.FailureKind{"exit 0": run.FailureBaselineGreen, "exit 127": run.FailureCheckBroken} {
		result := runBaselined(t, context.Background(), goldenAgent(isoRepo(t), script, missing), compose(newLoopAdapter()), goldenOptions(newGitWorkspaces(t)))
		requireStopped(t, result, "work", kind)
	}
}

// An isolated node keeps its own worktree; the proof gets a second one with the
// check in the same place.
func TestGoldenProofOfAnIsolatedNodeUsesAWorktreeOfItsOwn(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "a golden proof")
	src := sourceWithDirectory(t)
	before, w := sourceFingerprint(t, src), newGitWorkspaces(t)
	places := filepath.Join(t.TempDir(), "places")
	d := isolatedBaseline(src, "pwd -P >>"+places+"; test -f ../../made.txt")
	d.Nodes["a"].Loop.Gate.Config["cwd"] = filepath.Join(src, "sub", "dir")
	d.Nodes["a"].Loop.Baseline.GoldenPatch = goldenPatch(t, strings.ReplaceAll(goldenDone, "done", "made.txt"))
	result := runBaselined(t, context.Background(), d, shellRunner{agents: compose(newLoopAdapter())}, gitOptions(w, ""))
	requireSucceeded(t, result)
	data, err := os.ReadFile(places)
	if err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(preparedPath(t, result), "sub", "dir")
	ran := strings.Fields(string(data))
	if len(ran) != 3 || ran[0] != own || ran[2] != own || ran[1] == own || !strings.HasSuffix(ran[1], "/sub/dir") || !strings.HasPrefix(ran[1], w.root) {
		t.Fatalf("the check ran in %q, own worktree %s", ran, own)
	}
	requireNoTrace(t, src, before, w)
}

// A patch must not lead the check back to the source checkout.
func TestGoldenPatchThatReplacesTheCheckDirectoryIsNoProof(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "a golden proof")
	src := sourceWithDirectory(t)
	isoGit(t, src, "mv", "sub/dir", "moved")
	if err := os.Symlink(src, filepath.Join(src, "sub", "dir")); err != nil {
		t.Fatal(err)
	}
	isoGit(t, src, "add", "-A")
	patch := goldenPatch(t, isoGit(t, src, "diff", "--cached", "--no-renames", "HEAD")+"\n")
	isoGit(t, src, "reset", "-q", "--hard")
	before, w := sourceFingerprint(t, src), newGitWorkspaces(t)
	d := goldenAgent(filepath.Join(src, "sub", "dir"), "exit 1", patch)
	d.Nodes["work"].Config["workspace"] = src
	result := runBaselined(t, context.Background(), d, compose(newLoopAdapter()), goldenOptions(w))
	requireStopped(t, result, "work", run.FailureExecutor)
	if finished := eventsOf(result, events.NodeFinished)[0].Payload.(events.NodeFinishedPayload); len(finished.DiagnosticCodes) != 1 || finished.DiagnosticCodes[0] != "E_WORKSPACE_REPLACED" {
		t.Fatalf("node_finished %+v, error %v", finished, result.Failure.Err)
	}
	requireRedWithoutGolden(t, result)
	requireNoTrace(t, src, before, w)
}

// secondGate runs the first Gate call, the baseline, as usual and the second
// one, the proof, through proof.
func secondGate(e composition, proof func(context.Context, string, graph.NodeDefinition, map[string]graph.Value, runtime.ExecutionObservation) error) composition {
	var calls atomic.Int32
	base := e
	e.hook = func(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
		if n.Type == "gate" && calls.Add(1) == 2 {
			return nil, nil, proof(ctx, id, n, in, o)
		}
		return base.ExecuteNodeObserved(ctx, id, n, in, o)
	}
	return e
}

// roadmap: F1.4c-AC4
func TestCancellationDuringTheGoldenProofCancelsTheNodeAndRemovesTheWorktree(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "a golden proof")
	src := isoRepo(t)
	before, w, a := sourceFingerprint(t, src), newGitWorkspaces(t), newLoopAdapter()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := secondGate(compose(a), func(ctx context.Context, _ string, n graph.NodeDefinition, _ map[string]graph.Value, _ runtime.ExecutionObservation) error {
		if _, err := os.Stat(filepath.Join(n.Config["cwd"].(string), "done")); err != nil {
			t.Errorf("the patch was not applied: %v", err)
		}
		cancel()
		<-ctx.Done()
		return ctx.Err()
	})
	result := runBaselined(t, ctx, goldenAgent(src, "test -f done", goldenPatch(t, goldenDone)), e, goldenOptions(w))
	if node := nodeResult(result, "work"); result.State != run.RunCancelled || node.State != run.NodeCancelled || node.Failure != nil || len(a.calls) != 0 {
		t.Fatalf("run %s, node %+v, producer starts %d", result.State, node, len(a.calls))
	}
	requireRedWithoutGolden(t, result)
	requireNoTrace(t, src, before, w)
}

// A timeout or a signal says nothing about the check or the patch.
func TestGoldenProofWithoutAnExitStatusIsAnOperationalError(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "a golden proof")
	for _, tc := range []struct{ name, script, code string }{
		{"signal", "test -f done && kill -KILL $$; exit 1", events.CodeBaselineSignal},
		{"timeout", "test -f done && exec sleep 600; exit 1", events.CodeBaselineTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := isoRepo(t)
			before, w, a := sourceFingerprint(t, src), newGitWorkspaces(t), newLoopAdapter()
			executor := gate.Executor{}
			if tc.code == events.CodeBaselineTimeout {
				executor.TestBound = 50 * time.Millisecond
			}
			e := secondGate(compose(a), func(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) error {
				_, _, err := executor.ExecuteNodeObserved(ctx, id, n, in, o)
				return err
			})
			result := runBaselined(t, context.Background(), goldenAgent(src, tc.script, goldenPatch(t, goldenDone)), e, goldenOptions(w))
			requireStopped(t, result, "work", run.FailureExecutor)
			if finished := eventsOf(result, events.NodeFinished)[0].Payload.(events.NodeFinishedPayload); len(a.calls) != 0 || len(finished.DiagnosticCodes) != 1 || finished.DiagnosticCodes[0] != tc.code {
				t.Fatalf("producer starts %d, node_finished %+v, want %s", len(a.calls), finished, tc.code)
			}
			requireRedWithoutGolden(t, result)
			requireNoTrace(t, src, before, w)
		})
	}
}

type stuckWorktrees struct{ *gitWorkspaces }

func (stuckWorktrees) Remove(context.Context, runtime.Workspace) error { return errors.New("busy") }

func TestGoldenWorktreeThatCannotBeRemovedIsReported(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "a golden proof")
	src, w := isoRepo(t), newGitWorkspaces(t)
	result := runBaselined(t, context.Background(), goldenAgent(src, "exit 1", goldenPatch(t, goldenDone)), compose(newLoopAdapter()), goldenOptions(stuckWorktrees{w}))
	requireStopped(t, result, "work", run.FailureCheckUnproven)
	if result.Isolation == nil || len(result.Isolation.Retained) != 1 {
		t.Fatalf("isolation %+v", result.Isolation)
	}
	left := result.Isolation.Retained[0]
	if _, err := os.Stat(left.Path); err != nil || left.NodeID != "work" || left.Reason != events.ReleaseCleanupError {
		t.Fatalf("retained %+v (%v)", left, err)
	}
}

// roadmap: F1.4c-AC4
func TestGoldenPatchPreflight(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "a golden proof")
	src := isoRepo(t)
	isoWrite(t, src, "a.txt", "x\n")
	if err := os.Mkdir(filepath.Join(src, "untracked"), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	for name, tc := range map[string]struct {
		workspace, cwd string
		manager        runtime.WorkspaceManager
		code           string
	}{
		"no Git repository":                {outside, outside, newGitWorkspaces(t), "E_BASELINE_GOLDEN_NO_GIT"},
		"check outside the repository":     {src, outside, newGitWorkspaces(t), "E_LOOP_PREFLIGHT"},
		"check directory is not committed": {src, filepath.Join(src, "untracked"), newGitWorkspaces(t), "E_LOOP_PREFLIGHT"},
		"no manager":                       {src, src, nil, "E_LOOP_PREFLIGHT"},
		"a manager without golden proofs":  {src, src, &fakeWorkspaces{}, "E_LOOP_PREFLIGHT"},
	} {
		t.Run(name, func(t *testing.T) {
			d := goldenAgent(tc.workspace, "exit 1", "/none.diff")
			d.Nodes["work"].Loop.Gate.Config["cwd"] = tc.cwd
			a := newLoopAdapter()
			_, err := runtime.Run(context.Background(), d, map[string]graph.Value{"task": graph.NewStringValue("x")}, compose(a), goldenOptions(tc.manager))
			var preflight *run.PreflightError
			if !errors.As(err, &preflight) || len(a.calls) != 0 {
				t.Fatalf("error %v, producer starts %d", err, len(a.calls))
			}
			if got := preflight.Diagnostics.Diagnostics[0]; got.Code != tc.code || got.Location.Path != "nodes.work.loop.baseline.golden_patch" {
				t.Fatalf("diagnostic %+v, want %s", got, tc.code)
			}
		})
	}
}

// sourceWithCheck is a repository with a committed check command that is red.
func sourceWithCheck(t *testing.T) string {
	t.Helper()
	src := isoRepo(t)
	if err := os.WriteFile(filepath.Join(src, "check.sh"), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	isoGit(t, src, "add", "check.sh")
	isoGit(t, src, "commit", "-qm", "check")
	return src
}

// relativeCheck makes the loop's check the committed command, named relative to
// its directory.
func relativeCheck(d *graph.Definition, node string) *graph.Definition {
	d.Nodes[node].Loop.Gate.Config["command"] = "./check.sh"
	d.Nodes[node].Loop.Gate.Config["args"] = []string{}
	return d
}

// roadmap: F1.4c-AC4
func TestGoldenCheckThatCannotStartIsUnproven(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "a golden proof")
	src := sourceWithCheck(t)
	isoGit(t, src, "rm", "-q", "check.sh")
	patch := goldenPatch(t, isoGit(t, src, "diff", "--cached", "HEAD")+"\n")
	isoGit(t, src, "reset", "-q", "--hard")
	before, w, a := sourceFingerprint(t, src), newGitWorkspaces(t), newLoopAdapter()
	d := relativeCheck(goldenAgent(src, "", patch), "work")
	result := runBaselined(t, context.Background(), d, compose(a), goldenOptions(w))
	requireStopped(t, result, "work", run.FailureCheckUnproven)
	if text := result.Failure.Err.Error(); len(a.calls) != 0 || !strings.Contains(text, "the check could not start") {
		t.Fatalf("producer starts %d, failure %q", len(a.calls), text)
	}
	if g := onlyBaseline(t, result).Golden; g == nil || g.Classification != events.GoldenCheckUnproven || g.Check != nil || g.ExitCode != nil {
		t.Fatalf("golden %+v", g)
	}
	requireNoTrace(t, src, before, w)
}

// The relative command of the check is another file in the temporary worktree,
// which the allowlist of the source does not hold.
//
// roadmap: F1.4c-AC4
func TestGoldenCheckThatThePolicyRefusesBlocksTheNode(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "a golden proof")
	src := sourceWithCheck(t)
	before, w := sourceFingerprint(t, src), newGitWorkspaces(t)
	node := isolatedShell(src, "true", 2)
	delete(node.Config, "isolation")
	node.Config["policy"] = map[string]any{"commands": []any{"/bin/sh", filepath.Join(src, "check.sh")}}
	d := relativeCheck(feedTask(shellUnits(map[string]graph.NodeDefinition{"a": baselined(node, src, "")}), "a"), "a")
	d.Nodes["a"].Loop.Baseline.GoldenPatch = goldenPatch(t, goldenDone)
	var sink []events.Event
	options := launchOptions(graph.PolicyModeEnforce, &sink)
	options.Workspaces = w
	result := runBaselined(t, context.Background(), d, launchRunner{}, options)
	requireStopped(t, result, "a", run.FailurePolicyBlocked)
	if p := onlyBaseline(t, result); p.Classification != events.BaselineRed || p.Golden != nil {
		t.Fatalf("baseline %+v", p)
	}
	if failure := nodeResult(result, "a").Failure; !strings.Contains(failure.Err.Error(), "policy refused") {
		t.Errorf("failure %v, want the cause of the refusal", failure.Err)
	}
	requireNoTrace(t, src, before, w)
	requireRedWithoutGolden(t, result)
}

// movingHead commits to the source right after the isolation preflight.
type movingHead struct {
	*gitWorkspaces
	t *testing.T
}

func (m movingHead) Preflight(ctx context.Context, source string) (runtime.WorkspaceSource, error) {
	src, err := m.gitWorkspaces.Preflight(ctx, source)
	isoGit(m.t, source, "commit", "-q", "--allow-empty", "-m", "later")
	return src, err
}

// roadmap: F1.4c-AC4
func TestGoldenProofOfAnIsolatedNodeStartsFromTheBaseOfTheRun(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "a golden proof")
	src := isoRepo(t)
	base := isoGit(t, src, "rev-parse", "HEAD")
	heads := filepath.Join(t.TempDir(), "heads")
	d := isolatedBaseline(src, "git rev-parse HEAD >>"+heads+"; test -f made.txt")
	d.Nodes["a"].Loop.Baseline.GoldenPatch = goldenPatch(t, strings.ReplaceAll(goldenDone, "done", "made.txt"))
	w := movingHead{newGitWorkspaces(t), t}
	result := runBaselined(t, context.Background(), d, shellRunner{agents: compose(newLoopAdapter())}, gitOptions(w, ""))
	requireSucceeded(t, result)
	data, err := os.ReadFile(heads)
	if err != nil {
		t.Fatal(err)
	}
	// The baseline, the proof and the attempt.
	if got := strings.Fields(string(data)); !slices.Equal(got, []string{base, base, base}) || isoGit(t, src, "rev-parse", "HEAD") == base {
		t.Fatalf("the check saw %q, base %s", got, base)
	}
}

type brokenApply struct{ *gitWorkspaces }

func (brokenApply) ApplyPatch(context.Context, runtime.Workspace, string) error {
	return errors.New("git did not run")
}

// A Git that cannot apply says nothing about the patch: the red baseline stays in
// the trace and there is no golden result.
//
// roadmap: F1.4c-AC4
func TestGoldenPatchThatGitCannotApplyLeavesTheRedBaseline(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "a golden proof")
	src, w, a := isoRepo(t), newGitWorkspaces(t), newLoopAdapter()
	result := runBaselined(t, context.Background(), goldenAgent(src, "exit 1", goldenPatch(t, goldenDone)), compose(a), goldenOptions(brokenApply{w}))
	requireStopped(t, result, "work", run.FailureExecutor)
	requireRedWithoutGolden(t, result)
}

// The golden Check Result is bounded and redacted as the baseline's is.
//
// roadmap: F1.4c-AC6
func TestGoldenEvidenceAndReasonAreBoundedAndRedacted(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "a golden proof")
	options := goldenOptions(newGitWorkspaces(t))
	options.LogRedactions = []string{"CANARY"}
	long := `i=0; while [ $i -lt 400 ]; do printf 'xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx'; i=$((i+1)); done; `
	script := `if test -f done; then ` + long + `( ` + long + ` ) >&2; printf '\\ntool CANARY missing\\n' >&2; exit 3; fi; exit 1`
	result := runBaselined(t, context.Background(), goldenAgent(isoRepo(t), script, goldenPatch(t, goldenDone)), compose(newLoopAdapter()), options)
	golden := onlyBaseline(t, result).Golden
	if golden == nil || golden.Classification != events.GoldenCheckUnproven {
		t.Fatalf("golden %+v", golden)
	}
	evidence := golden.Check.Evidence[0]
	if len(evidence.Stdout) > events.MaxGateStream || len(evidence.Stderr) > events.MaxGateStream || len(golden.Reason) > events.MaxBaselineReason || evidence.StdoutOmitted == 0 {
		t.Fatalf("unbounded: %d/%d/%d", len(evidence.Stdout), len(evidence.Stderr), len(golden.Reason))
	}
	encoded, err := json.Marshal(result.Events)
	if err != nil || strings.Contains(string(encoded), "CANARY") || strings.Contains(string(evidence.Stderr), "CANARY") {
		t.Fatalf("a secret is in the trace (%v)", err)
	}
}
