package gitstate

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"reflect"
	"strings"

	domainrun "github.com/Neuvelia/tarmind/internal/domain/run"
)

// GuardResolver resolves the Git control locations of a worktree root. The
// guard calls it again after the run, so a test or an adapter can supply its
// own resolution; production passes GitControlPaths.
type GuardResolver func(ctx context.Context, root string) (ControlPaths, error)

// GuardError is a guard failure. Message is safe to show: it names no path and
// carries no Git output. The adapter that ran the agent wraps it in its own
// diagnostic code (claude_git, gemini_git, ...), so the guard knows no adapter.
type GuardError struct {
	Message string
	Cause   error
}

func (e *GuardError) Error() string { return e.Message }

// Unwrap exposes the retained cause to errors.Is and errors.As.
func (e *GuardError) Unwrap() error { return e.Cause }

// GuardMessage returns the safe message; the agent package reads it through an
// interface so it imports nothing from this package.
func (e *GuardError) GuardMessage() string { return e.Message }

func guardError(message string, cause error) error {
	return &GuardError{Message: message, Cause: cause}
}

// Guard detects writes to Git's own files, which Git snapshots exclude but
// which change what Git reports or runs: a hook, `core.fsmonitor` in a config,
// an exclude rule that hides a new file, or a `commondir`/`gitdir` redirect that
// makes Git read a directory the agent built. A file tool can write all of
// these, and the user's next plain `git` command can then run code. Every
// adapter whose agent has file-write tools runs it around the child (ADR-0051).
//
// The guard does not keep a list of dangerous files, because every new Git
// feature would be a bypass. It fingerprints, before the child starts and after
// it ends:
//
//   - the workspace's own `.git` entry (a directory, or a `gitdir:` file in a
//     linked worktree);
//   - every file of each Git directory, except data Git and the engine rewrite
//     during normal work and that names no code Git runs (see guardprint.go;
//     `objects/info/alternates`, `config.worktree` and the rebase/sequencer
//     todo lists stay guarded);
//   - the redirect files and config of every other linked worktree known
//     before and after the run (worktrees come and go while the engine runs
//     isolated nodes);
//   - hooks directories and files the local config names (ControlPaths).
//
// A `.git` entry that appears anywhere below the workspace, ignored folders
// included, fails the run too (nestedGitEntries).
//
// It also resolves the locations again after the run: if Git now reads a
// different directory, the run fails even when no fingerprint changed.
type Guard struct {
	resolve GuardResolver
	root    string
	control ControlPaths
	before  map[string]string
	nested  map[string]bool // the .git entries below root before the run
}

// MaxGuardFiles is the most files the guard fingerprints before it fails closed.
const MaxGuardFiles = maxGuardFiles

// NewGuard resolves the control locations and records the baseline
// fingerprints. Failures are *GuardError.
func NewGuard(ctx context.Context, root string, resolve GuardResolver) (*Guard, error) {
	control, err := resolveControl(ctx, resolve, root)
	if err != nil {
		return nil, guardError("cannot resolve the Git directory (Git 2.5 or later is required)", err)
	}
	before, err := fingerprintControl(root, control)
	if err != nil {
		return nil, guardError(guardFailure(err), err)
	}
	nested, err := nestedGitEntries(ctx, root, maxWorkspaceEntries)
	if err != nil {
		return nil, guardError(guardFailure(err), err)
	}
	return &Guard{resolve: resolve, root: root, control: control, before: before, nested: nested}, nil
}

// Verify fails with a *GuardError when Git would now read other locations, or
// when any guarded entry was added, changed, removed or had its mode changed,
// or when a `.git` entry appeared below the workspace. Only these errors carry a
// *run.GitControlChange; an error without one says that the guard could not
// look. A change is reported also when another part of the check failed.
// It runs even when the caller's context was cancelled: a cancelled run must
// still report what it left behind. The message names no path.
func (g *Guard) Verify(ctx context.Context) error {
	ctx = context.WithoutCancel(ctx)
	control, err := resolveControl(ctx, g.resolve, g.root)
	changed, unread := g.controlChanged()
	failure := guardError
	if changed {
		failure = changeError
	}
	if err != nil {
		return failure("cannot resolve the Git directory after execution; output rejected", err)
	}
	if !reflect.DeepEqual(control, g.control) {
		return changeError("Git now reads a different Git directory, config or hooks location; output rejected", nil)
	}
	if unread != nil {
		return failure(guardFailure(unread), unread)
	}
	nested, err := nestedGitEntries(ctx, g.root, maxWorkspaceEntries)
	if err != nil {
		return failure(guardFailure(err), err)
	}
	if appeared(g.nested, nested) {
		return changeError("a new .git entry appeared below the workspace during execution; output rejected. Look for new .git entries, ignored folders included, and delete them before you run again", nil)
	}
	if changed {
		return changeError("Git configuration, hooks, exclude rules or other Git files changed during execution; output rejected", nil)
	}
	return nil
}

// controlChanged compares the guarded entries with the baseline. Entries that
// exceed the guard budget have changed as well, because the baseline was within
// it; the error is returned beside that answer.
func (g *Guard) controlChanged() (bool, error) {
	after, err := fingerprintControl(g.root, g.control)
	if err != nil {
		return errors.Is(err, errGuardBudget), err
	}
	before := maps.Clone(g.before)
	dropTransientWorktrees(before, after)
	return !maps.Equal(before, after), nil
}

// changeError is a guardError for a change that the guard observed.
func changeError(message string, cause error) error {
	return guardError(message, &domainrun.GitControlChange{Cause: cause})
}

func resolveControl(ctx context.Context, resolve GuardResolver, root string) (ControlPaths, error) {
	control, err := resolve(ctx, root)
	if err != nil {
		return ControlPaths{}, err
	}
	if len(control.Dirs) == 0 || !allAbsolute(control.Dirs, control.Hooks, control.Files) {
		return ControlPaths{}, errors.New("git control locations must be absolute")
	}
	return control, nil
}

func guardFailure(err error) string {
	if errors.Is(err, errWorkspaceBudget) {
		return "the workspace holds too many files to search for new Git directories; output rejected"
	}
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
