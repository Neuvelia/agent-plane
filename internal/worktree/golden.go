package worktree

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// The golden proof of a loop check (F1.4c, ADR-0067 decision 4) tests a
// known-good patch in a worktree of its own that is never integrated.

// PreflightGolden resolves the repository that contains directory (the runner's
// working directory unless it is absolute) and its HEAD, for a worktree that a
// patch is tested in. Unlike Preflight it accepts uncommitted changes and merge
// drivers: the proof is about HEAD, and nothing of it is merged. It changes
// nothing on disk.
func PreflightGolden(ctx context.Context, directory, worktreeRoot string) (Source, error) {
	if err := requireGoldenPlatform(runtime.GOOS); err != nil {
		return Source{}, err
	}
	root, err := Repository(ctx, directory)
	if isGitExit(err, gitFatal) {
		return Source{}, fail(CodeNotRepository, "the workspace is not inside a non-bare Git worktree", err)
	}
	if err != nil {
		return Source{}, err
	}
	return preflight(ctx, root, worktreeRoot, "", rejectUnusableCheckout)
}

func requireGoldenPlatform(goos string) error {
	if goos == "linux" || goos == "darwin" {
		return nil
	}
	return fail(CodePlatform, fmt.Sprintf("the temporary worktree of a golden patch requires Darwin or Linux, not %s", goos), nil)
}

// rejectUnusableCheckout refuses a source whose checkout would be incomplete or
// would run commands.
func rejectUnusableCheckout(ctx context.Context, root string) error {
	if err := rejectSubmodules(ctx, root); err != nil {
		return err
	}
	return rejectFilterDrivers(ctx, root)
}

// ApplyPatch applies the unified diff in the file patch to the files of a
// worktree this manager created, not to its index and without a merge. Git
// refuses a patch that names a file outside the worktree or behind a symlink.
// No error holds anything of the patch or of Git's report about it.
func (m *Manager) ApplyPatch(ctx context.Context, h *Handle, patch string) error {
	if err := m.requireLive(h); err != nil {
		return err
	}
	if err := h.CheckDirectory("."); err != nil {
		return err
	}
	if err := requirePatchFile(patch); err != nil {
		return err
	}
	// Git writes the files through smudge filters, so the refusal is repeated
	// from inside the worktree.
	if err := rejectFilterDrivers(h.src.context(ctx), h.path); err != nil {
		return err
	}
	// The repository's own apply.* settings must not decide what applies.
	_, err := gitstate.Run(h.src.context(ctx), h.path, h.src.mutating(), "-c", "apply.whitespace=nowarn", "-c", "apply.ignoreWhitespace=no", "apply", patch)
	if gitExited(err) {
		return fail(CodePatch, "git could not apply the patch to the commit the node starts from", err)
	}
	if err != nil {
		return fail(CodeApply, "git could not run to apply the patch", err)
	}
	return nil
}

// requirePatchFile refuses what Git could not read, and a pipe or device, which
// could block it.
func requirePatchFile(patch string) error {
	info, err := os.Stat(patch)
	if err != nil || !filepath.IsAbs(patch) || !info.Mode().IsRegular() {
		return fail(CodePatchFile, "the patch file is missing or not a regular file", err)
	}
	file, err := os.Open(patch)
	if err != nil {
		return fail(CodePatchFile, "the patch file cannot be read", err)
	}
	return file.Close()
}
