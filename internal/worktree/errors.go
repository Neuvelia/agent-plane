package worktree

import (
	"errors"

	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// Code classifies a worktree failure for callers and trace consumers. Messages
// are written for the person who must fix the situation and never embed raw Git
// diagnostics, which are repository-controlled text.
type Code string

// Failure codes of this package.
const (
	CodeWorkspace     Code = "workspace"     // source is not a usable non-bare Git worktree root
	CodeGitVersion    Code = "git_version"   // Git missing or older than 2.38
	CodeDirtyTracked  Code = "dirty_tracked" // tracked files have uncommitted changes
	CodeSubmodule     Code = "submodule"     // source contains a gitlink
	CodeFilterDriver  Code = "filter_driver" // repository configures a Git filter or merge driver
	CodeWorktreeRoot  Code = "worktree_root" // unsafe or unusable worktree root
	CodePathTooLong   Code = "path_too_long" // a tracked path does not fit below the worktree root (Windows)
	CodeCreate        Code = "worktree_create"
	CodeSnapshot      Code = "snapshot"
	CodeNestedRepo    Code = "nested_repository" // a unit's worktree contains a nested repository
	CodeIntegrate     Code = "integrate"
	CodeRemove        Code = "worktree_remove"
	CodeProcessAlive  Code = "process_alive"       // a process started in the worktree may still run
	CodeReplaced      Code = "directory_replaced"  // a worktree directory no longer leads to itself
	CodeMounted       Code = "mounted"             // something is mounted inside the worktree
	CodeMountTable    Code = "mount_table"         // the list of mounts cannot be read
	CodeNotProven     Code = "worktree_not_proven" // a directory of an earlier process cannot be proven to be its worktree
	CodeInvalidInput  Code = "invalid_input"
	CodeDirectory     Code = "directory"            // a working directory cannot be mapped into a worktree
	CodePlatform      Code = "unsupported_platform" // isolation is not supported on this operating system
	CodeNotRepository Code = "not_repository"       // the workspace of a golden proof is not in a Git worktree
	CodePatchFile     Code = "patch_file"           // the patch cannot be read
	CodePatch         Code = "patch"                // Git refused to apply the patch
	CodeApply         Code = "apply"                // Git could not run to apply the patch
)

// Error is the error type of this package.
type Error struct {
	Code    Code
	Message string
	cause   error
}

func (e *Error) Error() string { return "worktree: " + e.Message }
func (e *Error) Unwrap() error { return e.cause }

// DirectoryRefused reports whether the failure is about a directory the graph
// names, which the runtime answers with its own suggestion.
func (e *Error) DirectoryRefused() bool { return e.Code == CodeDirectory }

// NotRepository reports whether a golden proof has no Git repository to use.
func (e *Error) NotRepository() bool { return e.Code == CodeNotRepository }

// PatchRefusal says why a patch file could not be read or applied, and is "" for
// a failure that says nothing about the patch.
func (e *Error) PatchRefusal() string {
	if e.Code == CodePatchFile || e.Code == CodePatch {
		return e.Message
	}
	return ""
}

// CleanupAdvice returns what the user must know before removing by hand a
// worktree that Remove kept because of a mount, because mounts could not be ruled
// out, because a process may still run in it or because its root was replaced, or
// that Adopt could not prove to be the
// run's own, and "" for every other failure.
func (e *Error) CleanupAdvice() string {
	if e.MountRefused() || e.Code == CodeProcessAlive || e.Code == CodeReplaced || e.Code == CodeNotProven {
		return e.Message
	}
	return ""
}

// MountRefused reports whether the failure is about a mount inside the worktree
// or a list of mounts that cannot be read.
func (e *Error) MountRefused() bool { return e.Code == CodeMounted || e.Code == CodeMountTable }

// ProcessAlive reports whether the worktree was kept because a process started in
// it may still run. An eighth exported method, because the runtime asks through
// its own interface and does not know Code.
func (e *Error) ProcessAlive() bool { return e.Code == CodeProcessAlive }

func fail(code Code, message string, cause error) *Error {
	return &Error{Code: code, Message: message, cause: cause}
}

// annotate returns cause, keeping the code and message of the *Error in of,
// with note added to the message.
func annotate(cause, of error, note string) error {
	var found *Error
	if !errors.As(of, &found) {
		return cause
	}
	return fail(found.Code, found.Message+"; "+note, cause)
}

func asRunError(err error, target **gitstate.RunError) bool { return errors.As(err, target) }

func asWorktreeError(err error, target **Error) bool { return errors.As(err, target) }
