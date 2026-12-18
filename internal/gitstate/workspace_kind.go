package gitstate

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// WorkspaceKind classifies why CanonicalWorkspace refused a folder. Callers
// compare it with errors.As on *WorkspaceError, never by message.
type WorkspaceKind string

// Workspace failure kinds.
const (
	WorkspaceMissing          WorkspaceKind = "missing"            // the folder does not exist
	WorkspaceNotAccessible    WorkspaceKind = "not_accessible"     // the folder exists but cannot be read
	WorkspaceNotGit           WorkspaceKind = "not_git_repository" // plain folder, file or bare repository
	WorkspaceNotRoot          WorkspaceKind = "not_repository_root"
	WorkspaceNoCommit         WorkspaceKind = "no_commit"
	WorkspaceGitUnavailable   WorkspaceKind = "git_unavailable"   // Git could not be started
	WorkspaceInspectionFailed WorkspaceKind = "inspection_failed" // Git ran but timed out, was cancelled or overflowed
)

// WorkspaceError is the error CanonicalWorkspace returns for a folder it
// refuses, other than a non-absolute path. Its text never names the folder.
type WorkspaceError struct {
	Kind    WorkspaceKind
	message string
	cause   error
}

func (e *WorkspaceError) Error() string { return "git scope: " + e.message }
func (e *WorkspaceError) Unwrap() error { return e.cause }

// WorkspaceFailure names the kind, so a delivery layer can read it through a
// local interface without importing this package.
func (e *WorkspaceError) WorkspaceFailure() string { return string(e.Kind) }

func refuse(kind WorkspaceKind, message string, cause error) error {
	return &WorkspaceError{Kind: kind, message: message, cause: cause}
}

// resolveWorkspaceRoot evaluates symlinks and proves the result is a readable
// directory, so later Git failures cannot be mistaken for filesystem ones.
func resolveWorkspaceRoot(workspace string) (string, error) {
	root, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		return "", refuse(fsKind(err), "workspace must exist and be accessible", err)
	}
	dir, err := os.Open(root)
	if err != nil {
		return "", refuse(fsKind(err), "workspace must exist and be accessible", err)
	}
	defer func() { _ = dir.Close() }() // read-only: a close failure loses nothing
	info, err := dir.Stat()
	if err != nil || !info.IsDir() {
		return "", refuse(WorkspaceNotGit, "workspace must be a non-bare Git worktree root", err)
	}
	return root, nil
}

func fsKind(err error) WorkspaceKind {
	if errors.Is(err, fs.ErrNotExist) {
		return WorkspaceMissing
	}
	return WorkspaceNotAccessible
}

// gitFailureKind maps a failed Git invocation to a kind; fallback names what
// a plain non-zero Git exit means at the call site.
func gitFailureKind(err error, fallback WorkspaceKind) WorkspaceKind {
	var runErr *RunError
	if !errors.As(err, &runErr) || runErr.Class == RunExit {
		return fallback
	}
	if runErr.Class == RunStart {
		return WorkspaceGitUnavailable
	}
	return WorkspaceInspectionFailed
}

// CanonicalWorkspace returns the symlink-resolved root of a non-bare Git
// worktree with a committed HEAD. A refusal other than a non-absolute path is
// a *WorkspaceError.
func CanonicalWorkspace(ctx context.Context, workspace string) (string, error) {
	if !filepath.IsAbs(workspace) {
		return "", fail("workspace", "workspace must be absolute", nil)
	}
	root, err := resolveWorkspaceRoot(workspace)
	if err != nil {
		return "", err
	}
	top, err := git(ctx, root, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", refuse(gitFailureKind(err, WorkspaceNotGit), "workspace must be a non-bare Git worktree root", err)
	}
	canonical, err := filepath.EvalSymlinks(strings.TrimSuffix(string(top), "\n"))
	if err != nil || canonical != root {
		return "", refuse(WorkspaceNotRoot, "workspace must equal the Git worktree root", err)
	}
	if _, err = git(ctx, root, "rev-parse", "--verify", "HEAD"); err != nil {
		return "", refuse(gitFailureKind(err, WorkspaceNoCommit), "workspace requires a committed HEAD", err)
	}
	return root, nil
}
