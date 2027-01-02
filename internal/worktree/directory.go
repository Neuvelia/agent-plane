package worktree

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Neuvelia/tarmind/internal/canonpath"
	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// Repository returns the canonical root of the Git worktree that contains cwd
// when cwd is absolute, or the process's working directory otherwise. A Shell
// node names only a working directory, so this is how its source repository is
// found (F3.1c, ADR-0041).
func Repository(ctx context.Context, cwd string) (string, error) {
	if err := requireShellPlatform(runtime.GOOS); err != nil {
		return "", err
	}
	what, dir := "cwd", cwd
	if !filepath.IsAbs(cwd) {
		var err error
		what = "the runner's working directory (cwd is relative or absent)"
		if dir, err = os.Getwd(); err != nil {
			return "", fail(CodeWorkspace, "cannot read the runner's working directory", err)
		}
	}
	resolved, err := canonpath.Resolve(dir)
	if err != nil {
		return "", fail(CodeDirectory, what+" is not an existing directory", err)
	}
	top, err := gitstate.Run(ctx, resolved, gitstate.RunOptions{}, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fail(CodeWorkspace, what+" is not inside a non-bare Git worktree", err)
	}
	root, err := canonpath.Resolve(strings.TrimSuffix(string(top.Stdout), "\n"))
	if err != nil {
		return "", fail(CodeWorkspace, "cannot resolve the root of the source repository", err)
	}
	return root, nil
}

// Directory returns the path of cwd relative to src.Root; a relative or empty
// cwd is resolved against that root. Symlinks are resolved in the source first
// and the result must be a directory of the base commit. A Git tree path never
// passes through a symlink, so the same path in a fresh worktree is a real
// directory inside it and cannot lead back to the source checkout.
func Directory(ctx context.Context, src Source, cwd string) (string, error) {
	path := cwd
	if !filepath.IsAbs(cwd) {
		// Not filepath.Join: cleaning "link/.." lexically would differ from
		// where the operating system ends up.
		path = src.Root + string(filepath.Separator) + cwd
	}
	resolved, err := canonpath.Resolve(path)
	if err != nil {
		return "", fail(CodeDirectory, "the directory does not exist in the source repository; it must exist in the base commit, before the run starts", err)
	}
	if !within(src.Root, resolved) {
		return "", fail(CodeDirectory, "the directory is outside the source repository", nil)
	}
	relative, err := filepath.Rel(src.Root, resolved)
	if err != nil {
		return "", fail(CodeDirectory, "the directory is outside the source repository", err)
	}
	if relative == "." {
		return relative, nil
	}
	kind, err := gitstate.Run(src.context(ctx), src.Root, gitstate.RunOptions{}, "cat-file", "-t", src.BaseSHA+":"+filepath.ToSlash(relative))
	if err != nil && !isGitExit(err, gitFatal) {
		return "", fail(CodeDirectory, "cannot read the base commit of the source repository", err)
	}
	if strings.TrimSpace(string(kind.Stdout)) != "tree" {
		return "", fail(CodeDirectory, "the directory is not part of the base commit, so an isolated worktree would not contain it; commit at least one file in it", nil)
	}
	return relative, nil
}

// gitFatal is the exit status of a Git command that could not resolve its
// argument, here a path the commit does not hold.
const gitFatal = 128

// requireShellPlatform refuses Shell isolation on a system F3.1 worktrees are
// not proven on. Windows is one of the supported systems since ADR-0082 W-T4.
func requireShellPlatform(goos string) error {
	switch goos {
	case "linux", "darwin", "windows":
		return nil
	}
	return fail(CodePlatform, fmt.Sprintf("workspace isolation of Shell nodes requires Darwin, Linux or Windows, not %s", goos), nil)
}
