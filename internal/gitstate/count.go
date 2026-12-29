package gitstate

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Neuvelia/tarmind/internal/canonpath"
)

// CountReason says why a working-tree count is unknown. It is a closed set of
// codes; it never carries a path, Git's stderr or any repository-controlled text.
type CountReason string

// Count reasons returned in CountError.Reason.
const (
	CountInvalid        CountReason = "invalid_workspace" // not an absolute path
	CountMissing        CountReason = "missing"           // the directory does not exist or is not a directory
	CountNotRepository  CountReason = "not_a_repository"  // not the root of a Git worktree
	CountGitUnavailable CountReason = "git_unavailable"   // Git could not be started or found
	CountTimeout        CountReason = "timeout"           // the time bound elapsed or the caller gave up
	CountFailed         CountReason = "git_failed"        // Git failed or its output was unusable
	CountFilterDriver   CountReason = "filter_driver"     // the repository configures a filter driver (status would run it)
	CountTooLarge       CountReason = "too_large"         // Git output exceeded the bound
)

const (
	countTimeout      = 3 * time.Second // per Git invocation
	countStdoutLimit  = 4 << 20         // status output bound
	countStatusFields = 2               // status code length
	countStatusPrefix = countStatusFields + 1
	countUntracked    = "??" // porcelain code of an untracked entry
	countIgnored      = "!!" // porcelain code of an ignored entry
)

// CountError is the only error CountWorkingTree returns.
type CountError struct {
	Reason CountReason
	cause  error
}

func (e *CountError) Error() string { return "git working tree count: " + string(e.Reason) }
func (e *CountError) Unwrap() error { return e.cause }

// WorkingTreeCount counts changed paths in a working tree. Modified is every
// tracked path whose index or working file differs from HEAD (staged or not,
// including deletions); Untracked is every path Git lists as untracked after
// the repository's own ignore rules. Ignored paths are never counted.
type WorkingTreeCount struct {
	Modified  int
	Untracked int
}

// CountWorkingTree reads the state of the Git worktree rooted exactly at
// workspace, through the hardened Run only: no hooks, no pager, no global or
// system config, no optional locks, bounded time and output. It returns paths
// to nobody: only the two counts leave this function. The workspace must be an
// absolute path naming the worktree root; a subdirectory of a repository is
// reported as not a repository so a count never describes a larger tree.
func CountWorkingTree(ctx context.Context, workspace string) (WorkingTreeCount, error) {
	if !filepath.IsAbs(workspace) {
		return WorkingTreeCount{}, &CountError{Reason: CountInvalid}
	}
	root, err := canonpath.Resolve(workspace)
	if err != nil {
		return WorkingTreeCount{}, &CountError{Reason: CountMissing, cause: err}
	}
	if info, statErr := os.Stat(root); statErr != nil || !info.IsDir() {
		return WorkingTreeCount{}, &CountError{Reason: CountMissing, cause: statErr}
	}
	if err := requireWorktreeRoot(ctx, root); err != nil {
		return WorkingTreeCount{}, err
	}
	if err := rejectFilterDrivers(ctx, root); err != nil {
		return WorkingTreeCount{}, err
	}
	out, err := observeStatus(ctx, root)
	if err != nil {
		return WorkingTreeCount{}, err
	}
	return parseStatus(out), nil
}

// observeStatus returns the status listing to count. On Windows it also checks
// the names in the tree, using the ignored folders of the same listing. If the
// longer listing with ignored entries fails (it may exceed the output bound),
// the plain one is counted and the check enters every folder.
func observeStatus(ctx context.Context, root string) ([]byte, error) {
	if runtime.GOOS != windowsOS {
		return countStatus(ctx, root)
	}
	out, err := countStatus(ctx, root, listIgnored)
	if err != nil {
		out, err = countStatus(ctx, root)
	}
	if err != nil {
		return nil, err
	}
	return out, checkCountNames(ctx, root, ignoredFolders(root, out))
}

// listIgnored adds ignored entries to a status listing. It leaves out a folder
// that merely holds ignored files only: Git may have missed a file there.
const listIgnored = "--ignored=matching"

func countStatus(ctx context.Context, root string, extra ...string) ([]byte, error) {
	args := []string{"status", "--porcelain=v1", "-z", "--no-renames", "--untracked-files=all", "--ignore-submodules=dirty"}
	return countRun(ctx, root, append(args, extra...)...)
}

// checkCountNames makes the count unknown, never too low, when the tree holds a
// name Git cannot observe (see CheckNames), under the same bound as one Git
// call. It does not enter the ignored folders: nothing in them is counted.
func checkCountNames(ctx context.Context, root string, ignored map[string]bool) error {
	walk := nameWalk{skip: ignored}
	ctx, cancel := context.WithTimeout(ctx, countTimeout)
	defer cancel()
	err := walk.check(ctx, root)
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return &CountError{Reason: CountTimeout, cause: err}
	}
	return &CountError{Reason: CountFailed, cause: err}
}

// ignoredFolders returns the full paths of the ignored folders in a status
// listing made with listIgnored; any other listing has none.
func ignoredFolders(root string, status []byte) map[string]bool {
	folders := map[string]bool{}
	for _, entry := range strings.Split(string(status), "\x00") {
		path, ignored := strings.CutPrefix(entry, countIgnored+" ")
		if folder, isFolder := strings.CutSuffix(path, "/"); ignored && isFolder {
			folders[filepath.Join(root, filepath.FromSlash(folder))] = true
		}
	}
	return folders
}

func requireWorktreeRoot(ctx context.Context, root string) error {
	out, err := countRun(ctx, root, "rev-parse", "--show-toplevel")
	if err != nil {
		var ce *CountError
		if errors.As(err, &ce) && ce.Reason == CountFailed {
			return &CountError{Reason: CountNotRepository, cause: err}
		}
		return err
	}
	top, evalErr := canonpath.Resolve(strings.TrimSuffix(string(out), "\n"))
	if evalErr != nil || top != root {
		return &CountError{Reason: CountNotRepository, cause: evalErr}
	}
	return nil
}

// rejectFilterDrivers refuses to run status in a repository whose configuration
// (included files too) defines a clean, smudge or process filter: status runs
// the clean filter of any file whose stat data changed, which executes a command
// named by the repository. A driver may have an empty name (`[filter ""]`).
// Such repositories (Git LFS included) are unknown.
func rejectFilterDrivers(ctx context.Context, root string) error {
	_, err := Run(ctx, root, RunOptions{Timeout: countTimeout, StdoutLimit: countStdoutLimit}, "config", "--get-regexp", `^filter\..*\.(clean|process|smudge)$`)
	if err == nil {
		return &CountError{Reason: CountFilterDriver}
	}
	var runErr *RunError
	if errors.As(err, &runErr) && runErr.Class == RunExit && runErr.ExitCode == 1 {
		return nil // exit status 1: no matching key
	}
	return classifyRunError(err)
}

func countRun(ctx context.Context, dir string, args ...string) ([]byte, error) {
	result, err := Run(ctx, dir, RunOptions{Timeout: countTimeout, StdoutLimit: countStdoutLimit}, args...)
	if err == nil {
		return result.Stdout, nil
	}
	return nil, classifyRunError(err)
}

func classifyRunError(err error) *CountError {
	var runErr *RunError
	if !errors.As(err, &runErr) {
		return &CountError{Reason: CountFailed, cause: err}
	}
	switch runErr.Class {
	case RunTimeout, RunCancelled:
		return &CountError{Reason: CountTimeout, cause: err}
	case RunStart:
		return &CountError{Reason: CountGitUnavailable, cause: err}
	case RunOutputLimit:
		return &CountError{Reason: CountTooLarge, cause: err}
	}
	return &CountError{Reason: CountFailed, cause: err}
}

// parseStatus counts the NUL-separated `status --porcelain=v1 -z` entries
// ("XY path"; with --no-renames there is no second path field).
func parseStatus(out []byte) WorkingTreeCount {
	var c WorkingTreeCount
	for _, entry := range bytes.Split(out, []byte{0}) {
		if len(entry) < countStatusPrefix {
			continue
		}
		switch string(entry[:countStatusFields]) {
		case countUntracked:
			c.Untracked++
		case countIgnored:
		default:
			c.Modified++
		}
	}
	return c
}
