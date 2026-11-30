package claudecode

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"reflect"
	"strings"
)

// gitGuard detects writes to Git's own files, which Git snapshots exclude but
// which change what Git reports or runs: a hook, `core.fsmonitor` in a config,
// an exclude rule that hides a new file, or a `commondir`/`gitdir` redirect that
// makes Git read a directory the agent built. A file tool can write all of
// these, and the user's next plain `git` command can then run code.
//
// The guard does not keep a list of dangerous files, because every new Git
// feature would be a bypass. It fingerprints, before the child starts and after
// it ends:
//
//   - the workspace's own `.git` entry (a directory, or a `gitdir:` file in a
//     linked worktree);
//   - every file of each Git directory, except data Git and the engine rewrite
//     during normal work and that names no code Git runs (see fingerprint.go;
//     `objects/info/alternates`, `config.worktree` and rebase/sequencer todo
//     lists stay guarded);
//   - the redirect files and config of every other linked worktree known
//     before and after the run (worktrees come and go while the engine runs
//     isolated nodes);
//   - hooks directories and files the local config names (gitstate).
//
// It also resolves the locations again after the run: if Git now reads a
// different directory, the run fails even when no fingerprint changed.
type gitGuard struct {
	workspaces Workspaces
	root       string
	control    GitControl
	before     map[string]string
}

// newGitGuard resolves the control locations through the Workspaces port and
// records the baseline fingerprints.
func (a Adapter) newGitGuard(ctx context.Context, root string) (*gitGuard, error) {
	control, err := resolveControl(ctx, a.Workspaces, root)
	if err != nil {
		return nil, fail("git", "cannot resolve the Git directory (Git 2.5 or later is required)", err)
	}
	before, err := fingerprintControl(root, control)
	if err != nil {
		return nil, fail("git", guardFailure(err), err)
	}
	return &gitGuard{workspaces: a.Workspaces, root: root, control: control, before: before}, nil
}

// verify fails with claude_git when Git would now read other locations, or
// when any guarded entry was added, changed, removed or had its mode changed.
// It runs even when the caller's context was cancelled: a cancelled run must
// still report what it left behind. The message names no path.
func (g *gitGuard) verify(ctx context.Context) error {
	control, err := resolveControl(context.WithoutCancel(ctx), g.workspaces, g.root)
	if err != nil {
		return fail("git", "cannot resolve the Git directory after execution; output rejected", err)
	}
	if !reflect.DeepEqual(control, g.control) {
		return fail("git", "Git now reads a different Git directory, config or hooks location; output rejected", nil)
	}
	after, err := fingerprintControl(g.root, g.control)
	if err != nil {
		return fail("git", guardFailure(err), err)
	}
	before := maps.Clone(g.before)
	dropTransientWorktrees(before, after)
	if !maps.Equal(before, after) {
		return fail("git", "Git configuration, hooks, exclude rules or other Git files changed during execution; output rejected", nil)
	}
	return nil
}

func resolveControl(ctx context.Context, workspaces Workspaces, root string) (GitControl, error) {
	control, err := workspaces.GitControl(ctx, root)
	if err != nil {
		return GitControl{}, err
	}
	if len(control.Dirs) == 0 || !allAbsolute(control.Dirs, control.Hooks, control.Files) {
		return GitControl{}, errors.New("git control locations must be absolute")
	}
	return control, nil
}

func guardFailure(err error) string {
	if errors.Is(err, errGuardBudget) {
		return "Git directory holds too many or too large files to guard; output rejected"
	}
	return "cannot fingerprint Git control files"
}

func allAbsolute(groups ...[]string) bool {
	for _, paths := range groups {
		for _, path := range paths {
			if !filepath.IsAbs(path) {
				return false
			}
		}
	}
	return true
}

// dropTransientWorktrees removes the entries of other linked worktrees that
// are being added or removed: the engine does that for isolated nodes while
// this one runs. A worktree is transient when its marker, `commondir` or
// `gitdir` is absent on either side (Git writes and deletes them one by one).
// A worktree complete on both sides stays compared.
func dropTransientWorktrees(before, after map[string]string) {
	names := map[string]bool{}
	for _, sums := range []map[string]string{before, after} {
		for key := range sums {
			if name, ok := worktreeMarker(key); ok {
				names[name] = true
			}
		}
	}
	for name := range names {
		if complete(before, name) && complete(after, name) {
			continue
		}
		deletePrefix(before, worktreeKey(name, ""))
		deletePrefix(after, worktreeKey(name, ""))
	}
}

func complete(sums map[string]string, name string) bool {
	present := func(rel string) bool { v := sums[worktreeKey(name, rel)]; return v != "" && v != "absent" }
	return present("") && present("commondir") && present("gitdir")
}

func worktreeMarker(key string) (string, bool) {
	rest, ok := strings.CutPrefix(key, worktreePrefix)
	if !ok || !strings.HasSuffix(rest, "/") {
		return "", false
	}
	name := strings.TrimSuffix(rest, "/")
	return name, !strings.Contains(name, "/")
}

func deletePrefix(sums map[string]string, prefix string) {
	for key := range sums {
		if strings.HasPrefix(key, prefix) {
			delete(sums, key)
		}
	}
}
