package main

import (
	"context"
	"errors"
	"io"
	"path/filepath"

	"github.com/Neuvelia/tarmind/internal/app/cleanup"
	"github.com/Neuvelia/tarmind/internal/store"
)

const worktreesName = "runs worktrees"

// errWorktreesPlatform: isolated Shell units also run on Windows, but nothing
// there proves yet what this command may delete (#702).
var errWorktreesPlatform = errors.New("runs worktrees is not supported on this platform: it runs on Linux and macOS only")

// cliWorktrees is the `worktrees` object of `runs worktrees --json`.
type cliWorktrees struct {
	Repository string            `json:"repository"`
	Items      []cliWorktreeItem `json:"items"`
}

// cliWorktreeItem is one worktree or ref. Absent fields are unknown or do not
// apply.
type cliWorktreeItem struct {
	Kind      string           `json:"kind"`
	Path      string           `json:"path,omitempty"`
	Ref       string           `json:"ref,omitempty"`
	RunID     string           `json:"run_id,omitempty"`
	RunState  cleanup.RunState `json:"run_state,omitempty"`
	RunStatus string           `json:"run_status,omitempty"`
	NodeID    string           `json:"node_id,omitempty"`
	Commit    string           `json:"commit,omitempty"`
	State     cleanup.State    `json:"state"`
	Reason    cleanup.Reason   `json:"reason"`
	Detail    string           `json:"detail"`
}

// The kinds of an item.
const (
	kindWorktree = "worktree"
	kindRef      = "ref"
)

// worktreesRequest is the parsed command line of `runs worktrees`.
type worktreesRequest struct {
	repo, storeDir                        string
	storeGiven                            bool
	jsonMode, remove, includeUnintegrated bool
}

func parseWorktrees(args []string) (worktreesRequest, error) {
	var request worktreesRequest
	fs := newFlagSet(worktreesName)
	fs.StringVar(&request.repo, "repo", ".", "`PATH` inside the source repository")
	fs.StringVar(&request.storeDir, "store-dir", defaultStoreDir, "run store `DIR`")
	fs.BoolVar(&request.remove, "remove", false, "remove what is removable (the default only lists)")
	fs.BoolVar(&request.includeUnintegrated, "include-unintegrated", false, "with --remove, also remove what holds changes or commits found nowhere else")
	fs.BoolVar(&request.jsonMode, "json", false, "emit one JSON document")
	if err := parseFlags(fs, args); err != nil {
		return request, err
	}
	request.storeGiven = flagGiven(fs, "store-dir")
	switch {
	case fs.NArg() != 0:
		return request, errors.New("runs worktrees takes no arguments")
	case request.includeUnintegrated && !request.remove:
		return request, errors.New("--include-unintegrated needs --remove")
	}
	return request, nil
}

// worktreesCommand is `tarmind runs worktrees` (ADR-0095) on the platform goos.
func worktreesCommand(ctx context.Context, goos string, args []string, stdout, stderr io.Writer) int {
	request, err := parseWorktrees(args)
	if err != nil {
		return usageError(worktreesName, err, wantsJSON(args), stdout, stderr)
	}
	if goos != "linux" && goos != "darwin" {
		return commandError(worktreesName, "error", "unsupported_platform", errWorktreesPlatform, nil, request.jsonMode, stdout, stderr, exitUsage)
	}
	if request.storeGiven {
		warnMissingStore(request.storeDir, stderr)
	}
	// Git runs in other directories: every path is resolved now.
	repo, repoErr := filepath.Abs(request.repo)
	storeDir, storeErr := filepath.Abs(request.storeDir)
	if err := errors.Join(repoErr, storeErr); err != nil {
		return commandError(worktreesName, "error", "internal", err, nil, request.jsonMode, stdout, stderr, exitInternal)
	}
	request.repo = repo
	return runWorktrees(ctx, newWorktreeCleaner(store.Store{Dir: storeDir}, repo), request, stdout, stderr)
}

func runWorktrees(ctx context.Context, cleaner *worktreeCleaner, request worktreesRequest, stdout, stderr io.Writer) int {
	report, err := cleaner.list(ctx)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return interruptedCommand(worktreesName, ctxErr, request.jsonMode, stdout, stderr)
	}
	if err != nil {
		return worktreesError(err, request.jsonMode, stdout, stderr)
	}
	status, code := "ok", exitOK
	if request.remove {
		failed := cleaner.removeAll(ctx, &report, request.includeUnintegrated)
		if failed {
			status, code = "error", exitInternal
		}
		if ctx.Err() != nil {
			status, code = "cancelled", exitInterrupted
		}
	}
	if request.jsonMode {
		return writeJSON(stdout, stderr, cliDocument{Command: worktreesName, Status: status, Diagnostics: nonNilDiagnostics(nil), Worktrees: &report}, code)
	}
	if err := renderWorktrees(stdout, report, request.remove); err != nil {
		return presentationError(err, stderr)
	}
	return code
}

// worktreesError reports why nothing could be listed.
func worktreesError(err error, jsonMode bool, stdout, stderr io.Writer) int {
	if errors.Is(err, errRepository) {
		return commandError(worktreesName, "error", "input", err, nil, jsonMode, stdout, stderr, exitRun)
	}
	return commandError(worktreesName, "error", "internal", err, nil, jsonMode, stdout, stderr, exitInternal)
}
