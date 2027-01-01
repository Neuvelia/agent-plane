package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Neuvelia/tarmind/internal/adapter/secretscan"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
	"github.com/Neuvelia/tarmind/internal/gitstate"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// gitWorkspaceScanner joins the two observation sources of F3.8 requirement 13:
// internal/gitstate says which files a node changed (ignored files included,
// because a leaked token usually lands in an ignored .env) and
// internal/adapter/secretscan reads them. It is composed here because adapters
// never import each other. Any failure to obtain Git evidence is reported as
// secrets.ErrUnobservable: the scan is then "unobserved", never "clean".
type gitWorkspaceScanner struct {
	files secretscan.Scanner
}

// configureSecretScan gives a run the Git-backed scanner. Only nodes with a
// secret grant, or whose paths.write the run detects (F3.9a T6b), reach it, so
// a graph with neither does no Git work.
func configureSecretScan(options *runtime.Options) {
	options.WorkspaceScanner = gitWorkspaceScanner{}
}

// Begin captures the Git state of root. The root must be exactly the top of a
// worktree with a HEAD (an isolated worktree, or a Shell cwd at the repository
// root); a subdirectory is unobserved in v0.
func (g gitWorkspaceScanner) Begin(ctx context.Context, root string) (runtime.ScanWindow, error) {
	absolute, err := absoluteScanRoot(root)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", secrets.ErrUnobservable, err)
	}
	baseline, err := gitstate.Capture(ctx, absolute)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", secrets.ErrUnobservable, err)
	}
	return gitScanWindow{baseline: baseline, files: g.files}, nil
}

// SearchWorkTree reads every file of the work tree at root that differs from
// the commit the run started from or is untracked, ignored files included
// (ADR-0029, amendment 2026-12-31). That commit is known for the repository of
// the graph; elsewhere HEAD stands for it and the report says so. The ignored
// files have bounds of their own, so that they never use up those of the
// others. Unlike the scan after a node, which spends its bounds on what the
// node changed, this one has every such file as a candidate, so it reads the
// newest of each group first.
func (g gitWorkspaceScanner) SearchWorkTree(ctx context.Context, root string, start secrets.RunStart, targets []secrets.ScanTarget) (secrets.ScanReport, error) {
	absolute, err := absoluteScanRoot(root)
	if err != nil {
		return secrets.ScanReport{}, fmt.Errorf("%w: %w", secrets.ErrUnobservable, err)
	}
	since := ""
	if top, err := gitstate.CanonicalWorkspace(ctx, absolute); err == nil && repoID(top) == start.RepoID {
		since = start.Commit
	}
	files, err := gitstate.Uncommitted(ctx, absolute, since)
	if err != nil {
		return secrets.ScanReport{}, fmt.Errorf("%w: %w", secrets.ErrUnobservable, err)
	}
	report := unsearched(files, since != "")
	reader := g.files
	reader.NewestFirst = true
	for _, paths := range [][]string{files.Paths, files.Ignored} {
		part, err := reader.ScanFiles(ctx, files.Root, paths, targets, secrets.DefaultScanLimits())
		if err != nil {
			return secrets.ScanReport{}, err
		}
		report = secrets.Merge(report, part)
	}
	return report, nil
}

// unsearched is the report of why the search of the files is incomplete.
func unsearched(files gitstate.UncommittedFiles, startKnown bool) secrets.ScanReport {
	var report secrets.ScanReport
	add := func(reason secrets.ScanGapReason, count int) {
		report.Gaps = append(report.Gaps, secrets.ScanGap{Reason: reason, Count: uint64(count)})
	}
	switch {
	case !startKnown:
		add(secrets.GapRunStartUnknown, 1)
	case files.Moved:
		add(secrets.GapCommittedContent, 1)
	}
	if files.Staged > 0 {
		add(secrets.GapStagedContent, files.Staged)
	}
	if files.Unlisted {
		add(secrets.GapUnreadable, 1)
	}
	if files.Warned {
		add(secrets.GapListingWarned, 1)
	}
	return report
}

// gitWorkTrees answers, for the permissions report, whether a node's directory
// is a Git work tree root that the scan window (Begin) can observe: the
// directory, resolved through symbolic links, is exactly the top of a non-bare
// work tree with a HEAD (gitstate.CanonicalWorkspace, F1.8), without submodules
// and unresolved merges (gitstate.CheckIndex, #455); a subdirectory and Windows
// are not (criterion A15, #399). It reads no file content, so Begin can still
// fail on an untracked nested repository or an unreadable file.
type gitWorkTrees struct{}

// workTreeTimeout bounds one answer, so a slow Git leaves the node unobserved.
const workTreeTimeout = 10 * time.Second

// WorkTreeRoot implements permissions.WorkTreeProber. On Windows the answer
// does not matter: the host reports no Git evidence there
// (hostprobe.gitEvidence), so no write is ever detected.
func (gitWorkTrees) WorkTreeRoot(ctx context.Context, dir string) bool {
	absolute, err := absoluteScanRoot(dir)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, workTreeTimeout)
	defer cancel()
	root, err := gitstate.CanonicalWorkspace(ctx, absolute)
	return err == nil && gitstate.CheckIndex(ctx, root) == nil
}

// absoluteScanRoot resolves the empty root to the runner's working directory;
// the environment is read here, never in the runtime.
func absoluteScanRoot(root string) (string, error) {
	if root == "" {
		return os.Getwd()
	}
	return filepath.Abs(root)
}

type gitScanWindow struct {
	baseline gitstate.Baseline
	files    secretscan.Scanner
}

// Scan reads the files changed since Begin and looks for the granted values.
// The report also lists the changed paths, read from the one Git snapshot, so
// a node without a grant (no targets) reads no file content at all.
func (w gitScanWindow) Scan(ctx context.Context, targets []secrets.ScanTarget) (secrets.ScanReport, error) {
	changed, err := gitstate.Changed(ctx, w.baseline)
	if err != nil {
		return secrets.ScanReport{}, fmt.Errorf("%w: %w", secrets.ErrUnobservable, err)
	}
	report, err := w.files.ScanFiles(ctx, w.baseline.Root, changed, targets, secrets.DefaultScanLimits())
	if err != nil {
		return secrets.ScanReport{}, err
	}
	report.Changed = changed
	return report, nil
}
