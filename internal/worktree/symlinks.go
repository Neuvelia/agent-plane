package worktree

import (
	"context"
	"runtime"
	"strings"

	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// CodeSymlinksUnsupported means a Windows checkout cannot reproduce base links.
const CodeSymlinksUnsupported Code = "symlinks_unsupported"

func checkBaseSymlinks(ctx context.Context, root, commit string) (bool, error) {
	if runtime.GOOS != "windows" {
		return false, nil
	}
	return checkWindowsSymlinks(ctx, root, commit)
}

// checkWindowsSymlinks inspects the base commit, not the current index.
// A mode-only listing keeps even a path containing a newline out of the scan.
func checkWindowsSymlinks(ctx context.Context, root, commit string) (bool, error) {
	modes, err := gitstate.Run(ctx, root, gitstate.RunOptions{Timeout: preflightTimeout},
		"ls-tree", "-r", "-z", "--format=%(objectmode)", commit)
	if err != nil {
		return false, fail(CodeWorkspace, "cannot read file modes in the base commit", err)
	}
	for mode := range strings.SplitSeq(string(modes.Stdout), "\x00") {
		if mode == "120000" {
			return true, requireSymlinkConfig(ctx, root)
		}
	}
	return false, nil
}

// requireSymlinkConfig uses Git’s checkout default of true for an unset key. Never
// force the key or create a probe link during read-only preflight (ADR-0082 §5).
func requireSymlinkConfig(ctx context.Context, root string) error {
	setting, err := gitstate.Run(ctx, root, gitstate.RunOptions{}, "config", "--type=bool", "--default=true", "--get", "core.symlinks")
	if err != nil {
		return fail(CodeWorkspace, "cannot read the repository's core.symlinks setting", err)
	}
	if strings.TrimSpace(string(setting.Stdout)) != "true" {
		return fail(CodeSymlinksUnsupported, "the base commit contains symbolic links; use a checkout with link support and core.symlinks=true or disable isolation", nil)
	}
	return nil
}
