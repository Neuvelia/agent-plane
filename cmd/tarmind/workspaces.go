package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/shell"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/worktree"
)

// isolationFlags are the F3.1 options shared by `run` and `serve`. Both are
// optional: they only matter to a graph that sets isolation: worktree or, for
// the root, golden_patch.
type isolationFlags struct {
	root   string
	retain string
}

func (f *isolationFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&f.root, "worktree-root", "", "create isolated worktrees and those of golden patches under `ABSOLUTE_PATH` (default: the user cache directory)")
	fs.StringVar(&f.retain, "retain-worktrees", string(runtime.RetainFailed), "keep isolated worktrees `WHEN`: never, failed or always")
}

// policy validates the flags without touching the filesystem.
func (f isolationFlags) policy() (runtime.RetainPolicy, error) {
	policy := runtime.RetainPolicy(f.retain)
	if policy == "" {
		policy = runtime.RetainFailed
	}
	switch policy {
	case runtime.RetainNever, runtime.RetainFailed, runtime.RetainAlways:
	default:
		return "", fmt.Errorf("--retain-worktrees must be never, failed or always, got %q", f.retain)
	}
	if strings.ContainsAny(f.root, "\x00\n\r") {
		return "", errors.New("--worktree-root contains control characters")
	}
	if f.root != "" && !filepath.IsAbs(f.root) {
		return "", errors.New("--worktree-root must be an absolute path")
	}
	return policy, nil
}

// configure sets the retention policy and, only when the graph asks for
// isolation or a golden proof, the workspace manager. Any other graph never
// reaches Git or the worktree root.
func (f isolationFlags) configure(def *graph.Definition, options *runtime.Options) error {
	policy, err := f.policy()
	if err != nil {
		return err
	}
	options.RetainWorktrees = policy
	if usesIsolation(def) || usesGoldenPatch(def) {
		options.Workspaces = &gitWorkspaces{root: f.root}
	}
	return nil
}

func usesIsolation(def *graph.Definition) bool {
	for _, n := range def.Nodes {
		if agent.RequestsWorktreeIsolation(n) || shell.RequestsWorktreeIsolation(n) {
			return true
		}
	}
	return false
}

// usesGoldenPatch reports whether a loop asks for the golden proof of F1.4c.
func usesGoldenPatch(def *graph.Definition) bool {
	for _, n := range def.Nodes {
		if n.Loop.GoldenPatch() != "" {
			return true
		}
	}
	return false
}

// gitWorkspaces adapts internal/worktree to the runtime's WorkspaceManager
// port. The manager (which creates the root directory) is built only after a
// source passed preflight, so a rejected run leaves nothing on disk.
type gitWorkspaces struct {
	root string
	// record is set once, before the run, by processRecorders.isolation; the
	// zero value records no Git process.
	record processRecorders

	mu  sync.Mutex
	mgr *worktree.Manager
}

type gitWorkspace struct{ handle *worktree.Handle }

func (w gitWorkspace) Path() string { return w.handle.Path() }

func (w gitWorkspace) CheckDirectory(relative string) error {
	return w.handle.CheckDirectory(relative)
}

func (g *gitWorkspaces) Preflight(ctx context.Context, sourceWorkspace string) (runtime.WorkspaceSource, error) {
	return g.preflight(func(root string) (worktree.Source, error) {
		return worktree.Preflight(ctx, sourceWorkspace, root)
	})
}

// PreflightAt implements runtime.ResumeWorkspaces.
func (g *gitWorkspaces) PreflightAt(ctx context.Context, sourceWorkspace, baseSHA string) (runtime.WorkspaceSource, error) {
	return g.preflight(func(root string) (worktree.Source, error) {
		return worktree.PreflightAt(ctx, sourceWorkspace, root, baseSHA)
	})
}

// PreflightGolden implements runtime.GoldenWorkspaces.
func (g *gitWorkspaces) PreflightGolden(ctx context.Context, directory string) (runtime.WorkspaceSource, error) {
	return g.preflight(func(root string) (worktree.Source, error) {
		return worktree.PreflightGolden(ctx, directory, root)
	})
}

// ApplyPatch implements runtime.GoldenWorkspaces.
func (g *gitWorkspaces) ApplyPatch(ctx context.Context, w runtime.Workspace, patch string) error {
	m, err := g.manager()
	if err != nil {
		return err
	}
	gw, ok := w.(gitWorkspace)
	if !ok {
		return errors.New("workspace was not created by this manager")
	}
	return m.ApplyPatch(ctx, gw.handle, patch)
}

// preflight runs check against the worktree root and builds the manager once
// the source passed.
func (g *gitWorkspaces) preflight(check func(root string) (worktree.Source, error)) (runtime.WorkspaceSource, error) {
	root, err := g.resolveRoot()
	if err != nil {
		return runtime.WorkspaceSource{}, err
	}
	src, err := check(root)
	if err != nil {
		return runtime.WorkspaceSource{}, err
	}
	if _, err := g.open(root, src); err != nil {
		return runtime.WorkspaceSource{}, err
	}
	return runtime.WorkspaceSource{Root: src.Root, BaseSHA: src.BaseSHA, LineEndings: src.LineEndings}, nil
}

// open returns the manager of the worktree root, building it on first use.
func (g *gitWorkspaces) open(root string, src worktree.Source) (*worktree.Manager, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	mgr, err := src.OpenManager(root, g.mgr)
	if err != nil {
		return nil, err
	}
	if g.mgr == nil {
		mgr.EndProcessesWith(g)
		if g.record.jobs != nil {
			g.record.jobs.under(mgr.Root())
		}
	}
	g.mgr = mgr
	return g.mgr, nil
}

// End implements worktree.Processes with the jobs of the run, if it keeps any.
func (g *gitWorkspaces) End(ctx context.Context, directory string) error {
	if g.record.jobs == nil {
		return nil
	}
	return g.record.jobs.End(ctx, directory)
}

// Repository and Directory implement runtime.WorkspaceDirectories (F3.1c).
func (*gitWorkspaces) Repository(ctx context.Context, cwd string) (string, error) {
	return worktree.Repository(ctx, cwd)
}

func (*gitWorkspaces) Directory(ctx context.Context, s runtime.WorkspaceSource, cwd string) (string, error) {
	return worktree.Directory(ctx, nodeWorkspaces{}.source(s), cwd)
}

// resolveRoot applies the default, the user cache directory, never a path
// relative to the working directory.
func (g *gitWorkspaces) resolveRoot() (string, error) {
	if g.root != "" {
		return g.root, nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("no default worktree root (pass --worktree-root): %w", err)
	}
	return filepath.Join(cache, "tarmind", worktree.DefaultRootLeaf), nil
}

func (g *gitWorkspaces) manager() (*worktree.Manager, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.mgr == nil {
		return nil, errors.New("workspace manager used before preflight")
	}
	return g.mgr, nil
}

// The runtime asks for NodeWorkspaces only if the manager has it: without this a
// changed signature would silently record nothing.
var _ runtime.NodeWorkspaces = (*gitWorkspaces)(nil)

var _ runtime.ResumeWorkspaces = (*gitWorkspaces)(nil)

var _ runtime.WorkspaceViews = (*gitWorkspaces)(nil)

var _ runtime.GoldenWorkspaces = (*gitWorkspaces)(nil)

// nodeWorkspaces is gitWorkspaces working for one node: its Create and
// Integrate record their Git processes as that node's (ADR-0083).
type nodeWorkspaces struct {
	*gitWorkspaces
	recorder proctree.Recorder
}

// ForNode implements runtime.NodeWorkspaces.
func (g *gitWorkspaces) ForNode(nodeID string) runtime.WorkspaceManager {
	return nodeWorkspaces{gitWorkspaces: g, recorder: g.record.of(store.ProcessGit, nodeID)}
}

// source names every field: one that is left out here would be lost silently.
func (n nodeWorkspaces) source(s runtime.WorkspaceSource) worktree.Source {
	return worktree.Source{Root: s.Root, BaseSHA: s.BaseSHA, LineEndings: s.LineEndings, Recorder: n.recorder}
}

func (n nodeWorkspaces) Create(ctx context.Context, s runtime.WorkspaceSource, runID, nodeRunID string) (runtime.Workspace, error) {
	m, err := n.manager()
	if err != nil {
		return nil, err
	}
	h, err := m.Create(ctx, n.source(s), runID, nodeRunID)
	if err != nil {
		return nil, err
	}
	return gitWorkspace{h}, nil
}

func (n nodeWorkspaces) Integrate(ctx context.Context, s runtime.WorkspaceSource, tipRef, recordedTip string, unit runtime.IntegrationUnit) (runtime.WorkspaceIntegration, error) {
	m, err := n.manager()
	if err != nil {
		return runtime.WorkspaceIntegration{}, err
	}
	res, err := m.Integrate(ctx, n.source(s), tipRef, recordedTip, worktree.Unit(unit))
	return runtime.WorkspaceIntegration{Conflict: res.Conflict, ConflictPaths: res.ConflictPaths, Omitted: res.Omitted, TipCommit: res.TipCommit, ChangedPaths: res.ChangedPaths, OutOfScope: res.OutOfScope, OutOfScopeByMerge: res.OutOfScopeByMerge}, err
}

// ViewRef implements runtime.WorkspaceViews.
func (*gitWorkspaces) ViewRef(runID, nodeID string) (string, error) {
	return worktree.ViewRef(runID, nodeID)
}

// BuildView implements runtime.WorkspaceViews.
func (n nodeWorkspaces) BuildView(ctx context.Context, s runtime.WorkspaceSource, ref string, units []runtime.ViewUnit) (runtime.WorkspaceView, error) {
	m, err := n.manager()
	if err != nil {
		return runtime.WorkspaceView{}, err
	}
	inputs := make([]worktree.ViewUnit, len(units))
	for i, unit := range units {
		inputs[i] = worktree.ViewUnit(unit)
	}
	result, err := m.BuildView(ctx, n.source(s), ref, inputs)
	view := runtime.WorkspaceView{Commit: result.Commit}
	if c := result.Conflict; c != nil {
		view.Conflict = &runtime.ViewConflict{Unit: c.Unit, TipCommit: c.TipCommit, Paths: c.Paths, Omitted: c.Omitted}
	}
	return view, err
}

// BuildView without a node records nothing, like Integrate.
func (g *gitWorkspaces) BuildView(ctx context.Context, s runtime.WorkspaceSource, ref string, units []runtime.ViewUnit) (runtime.WorkspaceView, error) {
	return nodeWorkspaces{gitWorkspaces: g}.BuildView(ctx, s, ref, units)
}

// ResetIntegration implements runtime.ResumeWorkspaces.
func (n nodeWorkspaces) ResetIntegration(ctx context.Context, s runtime.WorkspaceSource, tipRef string, reset resume.IntegrationReset) error {
	m, err := n.manager()
	if err != nil {
		return err
	}
	return m.ResetIntegration(ctx, n.source(s), tipRef, reset.From, reset.To)
}

// Adopt implements runtime.ResumeWorkspaces. A resume that only finishes the run
// has had no preflight, so the manager may be built here.
func (n nodeWorkspaces) Adopt(ctx context.Context, s runtime.WorkspaceSource, abandoned runtime.AbandonedWorkspace) (runtime.Workspace, error) {
	root, err := n.resolveRoot()
	if err != nil {
		return nil, err
	}
	if absent(root) && absent(abandoned.RecordedPath) {
		return nil, nil // nothing to find, so no worktree root is created
	}
	m, err := n.open(root, n.source(s))
	if err != nil {
		if path := worktree.Present(root, abandoned.RunID, abandoned.NodeRunID); path != "" {
			return gitWorkspace{worktree.Named(path)}, err
		}
		return nil, err
	}
	h, err := m.Adopt(ctx, n.source(s), worktree.Abandoned(abandoned))
	if h == nil {
		return nil, err
	}
	return gitWorkspace{h}, err
}

// absent reports that nothing is at path; an empty path names nothing.
func absent(path string) bool {
	if path == "" {
		return true
	}
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}

// ResetIntegration without a node records nothing, like Integrate.
func (g *gitWorkspaces) ResetIntegration(ctx context.Context, s runtime.WorkspaceSource, tipRef string, reset resume.IntegrationReset) error {
	return nodeWorkspaces{gitWorkspaces: g}.ResetIntegration(ctx, s, tipRef, reset)
}

// Adopt implements runtime.ResumeWorkspaces.
func (g *gitWorkspaces) Adopt(ctx context.Context, s runtime.WorkspaceSource, abandoned runtime.AbandonedWorkspace) (runtime.Workspace, error) {
	return nodeWorkspaces{gitWorkspaces: g}.Adopt(ctx, s, abandoned)
}

// Create and Integrate without a node record nothing; the runtime calls ForNode.
func (g *gitWorkspaces) Create(ctx context.Context, s runtime.WorkspaceSource, runID, nodeRunID string) (runtime.Workspace, error) {
	return nodeWorkspaces{gitWorkspaces: g}.Create(ctx, s, runID, nodeRunID)
}

// Integrate implements runtime.WorkspaceManager.
func (g *gitWorkspaces) Integrate(ctx context.Context, s runtime.WorkspaceSource, tipRef, recordedTip string, unit runtime.IntegrationUnit) (runtime.WorkspaceIntegration, error) {
	return nodeWorkspaces{gitWorkspaces: g}.Integrate(ctx, s, tipRef, recordedTip, unit)
}

func (g *gitWorkspaces) Snapshot(ctx context.Context, w runtime.Workspace, ref string) (runtime.WorkspaceSnapshot, error) {
	m, err := g.manager()
	if err != nil {
		return runtime.WorkspaceSnapshot{}, err
	}
	gw, ok := w.(gitWorkspace)
	if !ok {
		return runtime.WorkspaceSnapshot{}, errors.New("workspace was not created by this manager")
	}
	res, err := m.Snapshot(ctx, gw.handle, ref)
	return runtime.WorkspaceSnapshot{Commit: res.Commit, ChangedPaths: res.ChangedPaths}, err
}

// Delivered implements runtime.WorkspaceManager; it only reads, so it records
// no Git process.
func (g *gitWorkspaces) Delivered(ctx context.Context, w runtime.Workspace) ([]string, error) {
	m, err := g.manager()
	if err != nil {
		return nil, err
	}
	gw, ok := w.(gitWorkspace)
	if !ok {
		return nil, errors.New("workspace was not created by this manager")
	}
	return m.Delivered(ctx, gw.handle)
}

func (g *gitWorkspaces) Remove(ctx context.Context, w runtime.Workspace) error {
	m, err := g.manager()
	if err != nil {
		return err
	}
	gw, ok := w.(gitWorkspace)
	if !ok {
		return errors.New("workspace was not created by this manager")
	}
	return m.Remove(ctx, gw.handle)
}

func (*gitWorkspaces) UnitRef(runID, nodeID string) (string, error) {
	return worktree.UnitRef(runID, nodeID)
}

func (*gitWorkspaces) IntegratedRef(runID string) (string, error) {
	return worktree.IntegratedRef(runID)
}
