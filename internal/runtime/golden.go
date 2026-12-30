package runtime

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// The golden proof (F1.4c, ADR-0067 decision 4) shows that a red check can turn
// green: before attempt 1 the check runs in a temporary worktree with a
// known-good patch applied. The worktree belongs to the worker of the baseline
// and is gone when that worker returns; nothing of it is integrated.

const goldenNoGitCode = "E_BASELINE_GOLDEN_NO_GIT"

// GoldenWorkspaces is the optional capability of a WorkspaceManager that serves
// golden proofs. A graph that asks for one fails preflight without it. Errors
// are safe to show; they never hold the content of a patch.
type GoldenWorkspaces interface {
	// PreflightGolden resolves the repository that contains directory, or the
	// runner's working directory unless directory is absolute, at its HEAD. The
	// error of a directory outside any repository has a NotRepository() bool
	// method that returns true.
	PreflightGolden(ctx context.Context, directory string) (WorkspaceSource, error)
	// ApplyPatch applies the unified diff in the file patch to the files of
	// workspace. The error for a file that cannot be read or applied has a
	// PatchRefusal() string method that says which; it is "" for other failures.
	ApplyPatch(ctx context.Context, workspace Workspace, patch string) error
}

// goldenProof is what preflight established for the proof of one node.
type goldenProof struct {
	patch   string
	patches GoldenWorkspaces
	// place holds the manager, source and cleanup bound; its nodes are unused.
	place isolationPlan
	cwd   string // of the check, relative to the root of the source
	// writes is the node's cwd relative to the check's, set when the policy
	// holds the check's writes: its paths.write patterns start there, in the
	// worktree of the proof too.
	writes string
}

// preflightGolden resolves the repository and the check directory of every node
// of d that asks for a golden proof, and the node's cwd where launch holds the
// check's writes. It creates nothing. The patch file is read only when the proof
// runs, so an earlier node may write it.
func preflightGolden(ctx context.Context, d *graph.Definition, options Options, isolation isolationPlan, launch map[string]LaunchRestrictions) (map[string]goldenProof, error) {
	proofs := map[string]goldenProof{}
	for _, id := range sortedDefinitionIDs(d) {
		patch := d.Nodes[id].Loop.GoldenPatch()
		if patch == "" {
			continue
		}
		proof, err := prepareGolden(ctx, d, id, options.Workspaces, isolation)
		if err == nil && launch[id].Enforce.Writes.Declared {
			proof.writes, err = proof.writeRoot(ctx, d.Nodes[id])
		}
		if err != nil {
			return nil, explainGolden(d, id, err)
		}
		proof.patch = patch
		proofs[id] = proof
	}
	return proofs, nil
}

func explainGolden(d *graph.Definition, id string, err error) error {
	diagnostic := graph.Diagnostic{
		Severity: graph.SeverityError, Code: "E_LOOP_PREFLIGHT", GraphID: d.ID,
		Location:   graph.DiagnosticLocation{NodeID: id, Path: "nodes." + id + ".loop.baseline.golden_patch"},
		Message:    fmt.Sprintf("node %q: golden_patch cannot be tested: %v", id, err),
		Suggestion: "golden_patch needs Linux or macOS and a Git repository without submodules and filter drivers whose HEAD contains the cwd of the check, and of a step whose paths.write is enforced; fix that or remove golden_patch",
	}
	var missing interface{ NotRepository() bool }
	if errors.As(err, &missing) && missing.NotRepository() {
		diagnostic.Code = goldenNoGitCode
		diagnostic.Message = fmt.Sprintf("node %q: golden_patch needs a Git repository: %v", id, err)
		diagnostic.Suggestion = "run the loop in a Git repository with a commit, or remove golden_patch"
	}
	return &run.PreflightError{Diagnostics: graph.ValidationResult{Diagnostics: []graph.Diagnostic{diagnostic}}}
}

// prepareGolden takes the source of an isolated node from its isolation, so
// that the proof and the attempts start from one repository and commit.
func prepareGolden(ctx context.Context, d *graph.Definition, id string, manager WorkspaceManager, isolation isolationPlan) (goldenProof, error) {
	n := d.Nodes[id]
	patches, ok := manager.(GoldenWorkspaces)
	if !ok {
		return goldenProof{}, errors.New("this run has no workspace manager that can apply a patch")
	}
	proof := goldenProof{patches: patches, place: isolationPlan{manager: manager, source: isolation.source, timeout: isolation.timeout}}
	var err error
	if !isolation.nodes[id] {
		if proof.place.source, err = patches.PreflightGolden(ctx, producerDirectory(n)); err != nil {
			return goldenProof{}, err
		}
	}
	proof.cwd, err = proof.place.directory(ctx, "loop.gate.config.cwd", configText(n.Loop.Gate.Config, "cwd"))
	return proof, err
}

// writeRoot is the cwd of the node relative to the check's, both as places of
// the source.
func (p goldenProof) writeRoot(ctx context.Context, n graph.NodeDefinition) (string, error) {
	node, err := p.place.directory(ctx, "config.cwd", producerDirectory(n))
	if err != nil {
		return "", err
	}
	return filepath.Rel(p.cwd, node)
}

// producerDirectory is the directory a node names as its place of work.
func producerDirectory(n graph.NodeDefinition) string {
	if n.Type == nodeTypeShell {
		return configText(n.Config, "cwd")
	}
	return configText(n.Config, "workspace")
}

// goldenCheck is the run of one node's Gate that its proof needs.
type goldenCheck struct {
	executor Executor
	request  nodeWork
	bound    map[string]graph.Value // the Gate inputs of the baseline
}

// proveGolden runs the golden proof of a node whose baseline is red and has
// none of its own error yet. work keeps its nil error only when the check is
// green with the patch.
func (m *runMachine) proveGolden(ctx context.Context, check goldenCheck, work completedNode) completedNode {
	id := check.request.id
	proof, ok := m.golden[id]
	if !ok {
		return work
	}
	place := proof.place
	// The proof starts where the attempts of the node start: in its view when
	// it has one (F3.1b), else at the commit preflight resolved.
	if base := check.request.isolated.base; base != "" {
		place.source.BaseSHA = base
	}
	workspace, err := place.managerFor(id).Create(ctx, place.source, string(m.result.RunID), string(m.nodes[id].NodeRunID)+run.GoldenNodeRunSuffix)
	if err != nil {
		work.err = firstError(ctx, &isolationError{code: "E_WORKSPACE_CREATE", err: fmt.Errorf("creating the worktree of the golden proof for node %q: %w", id, err)})
		return work
	}
	if err := proof.prepare(ctx, workspace); err != nil {
		work.err = firstError(ctx, err)
		work = recordRefusedPatch(work)
	} else {
		check.request.node.Loop = proof.moved(check.request.node.Loop, workspace)
		work = m.checkGolden(ctx, check, work)
	}
	work.loopBaseline.leftover = place.removeGolden(ctx, id, workspace)
	return work
}

// recordRefusedPatch records golden_broken for a patch that could not be used.
// The run result names the patch file; the event does not. A cancelled proof and
// a Git that did not run are no answer and add nothing.
func recordRefusedPatch(work completedNode) completedNode {
	var refused *patchRefused
	if !errors.As(work.err, &refused) {
		return work
	}
	golden := &events.GoldenResult{Classification: events.GoldenBroken, Reason: "golden patch: " + refused.refusal}
	if invalid := work.loopBaseline.prove(golden); invalid != nil {
		work.err = invalid
	}
	return work
}

// patchRefused is a golden_broken stop that also carries the refusal of the
// patch without the path of its file.
type patchRefused struct {
	*baselineStop
	refusal string
}

// Unwrap lets the node's failure kind be read from the stop.
func (e *patchRefused) Unwrap() error { return e.baselineStop }

// firstError is the error of a finished context, else err.
func firstError(ctx context.Context, err error) error {
	if stopped := ctx.Err(); stopped != nil {
		return stopped
	}
	return err
}

// prepare applies the patch in workspace. The patch may have put a symlink to
// the source in the way of the check, which must not run there.
func (p goldenProof) prepare(ctx context.Context, workspace Workspace) error {
	if err := p.apply(ctx, workspace); err != nil {
		return err
	}
	if err := workspace.CheckDirectory(p.cwd); err != nil {
		return &isolationError{code: codeWorkspaceReplaced, err: fmt.Errorf("the golden patch replaces the directory of the check: %w", err)}
	}
	return nil
}

// moved returns loop with the cwd of its Gate in the same place of workspace.
func (p goldenProof) moved(loop *graph.LoopDefinition, workspace Workspace) *graph.LoopDefinition {
	copied := *loop
	copied.Gate.Config = cloneConfig(copied.Gate.Config)
	copied.Gate.Config["cwd"] = filepath.Join(workspace.Path(), p.cwd)
	return &copied
}

// checkGolden runs the Gate that check names.
func (m *runMachine) checkGolden(ctx context.Context, check goldenCheck, work completedNode) completedNode {
	request := check.request
	gate := m.invoke(withoutCheckOutput(ctx), check.executor, request.id, request.node.Loop.GateNode(), check.bound, "", 0, nil, nil, nil, request.redactor)
	work.shutdown = gate.shutdown
	if err := ctx.Err(); err != nil {
		work.err = err
		return work
	}
	if gate.blocked != nil {
		work.blocked, work.err = gate.blocked, gate.err // the refusal says why
		return work
	}
	golden, err := judgeGolden(gate)
	work.err = err
	if golden != nil {
		if invalid := work.loopBaseline.prove(golden); invalid != nil {
			work.err = invalid
		}
	}
	return work
}

// apply tells a patch that cannot be used, which is an answer about the proof,
// from a Git that could not run, which is none.
func (p goldenProof) apply(ctx context.Context, workspace Workspace) error {
	err := p.patches.ApplyPatch(ctx, workspace, p.patch)
	if err == nil {
		return nil
	}
	var refused interface{ PatchRefusal() string }
	if errors.As(err, &refused) && refused.PatchRefusal() != "" {
		stop := &baselineStop{kind: run.FailureGoldenBroken, reason: fmt.Sprintf("golden patch %q: %s", p.patch, refused.PatchRefusal())}
		return &patchRefused{baselineStop: stop, refusal: refused.PatchRefusal()}
	}
	return &baselineError{code: events.CodeBaselineError, err: err}
}

// judgeGolden gives the fact of the proof and, for any verdict but green, the
// stop it means. A timeout, a signal or an unusable observation is an operational
// error without a fact.
func judgeGolden(gate completedNode) (*events.GoldenResult, error) {
	const unproven = "the golden patch does not turn the check green: "
	if startFailureReason(gate) != "" {
		return stoppedGolden(events.GoldenResult{Classification: events.GoldenCheckUnproven, Reason: unproven + "the check could not start"})
	}
	if err := gateObservationError(gate); err != nil {
		return nil, operationalBaseline(err)
	}
	evidence := gate.check.Evidence[0] // a valid test_command check has exactly one, with an exit code
	golden := events.GoldenResult{Classification: events.GoldenGreen, ExitCode: evidence.ExitCode, Check: gate.check}
	if gate.check.Verdict == events.CheckGreen {
		return &golden, nil
	}
	golden.Classification, golden.Reason = events.GoldenCheckUnproven, unproven+exitReason(evidence)
	return stoppedGolden(golden)
}

func stoppedGolden(golden events.GoldenResult) (*events.GoldenResult, error) {
	return &golden, &baselineStop{kind: run.FailureKind(golden.Classification), reason: golden.Reason}
}

// removeGolden removes the worktree of a proof, also after a cancellation. One
// that stays on disk is reported and, like every failed cleanup, changes no
// outcome (ADR-0024).
func (p isolationPlan) removeGolden(ctx context.Context, id string, workspace Workspace) *run.RetainedWorkspace {
	err := p.remove(ctx, workspace)
	if err == nil {
		return nil
	}
	left := run.RetainedWorkspace{NodeID: id, Path: workspace.Path(), Reason: events.ReleaseCleanupError}
	var refusal cleanupRefusal
	if errors.As(err, &refusal) {
		left.CleanupAdvice = refusal.CleanupAdvice()
	}
	return &left
}

// remove deletes a worktree under a context detached from cancellation (a
// cancelled run must still clean up) but bounded in time.
func (p isolationPlan) remove(ctx context.Context, w Workspace) error {
	timeout := p.timeout
	if timeout <= 0 {
		timeout = defaultCleanupTimeout
	}
	bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	return p.manager.Remove(bounded, w)
}
