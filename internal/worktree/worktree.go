package worktree

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Neuvelia/tarmind/internal/canonpath"
	"github.com/Neuvelia/tarmind/internal/gitstate"
	"github.com/Neuvelia/tarmind/internal/privatedir"
)

const (
	// Checking out a large repository or staging a large worktree can take far
	// longer than the five seconds used for read-only inspection.
	mutateTimeout = 10 * time.Minute
	// Commits are created from a fixed identity so no user configuration is read.
	commitIdentity = "tarmind"
	commitEmail    = "tarmind@localhost.invalid"
)

var identityArgs = []string{"-c", "user.name=" + commitIdentity, "-c", "user.email=" + commitEmail, "-c", "commit.gpgsign=false"}

// Manager owns a worktree root directory and the handles created in it. It
// removes only handles it created itself or adopted from an earlier process of
// the same run after proving them (Adopt).
type Manager struct {
	root string // canonical, mode 0700, outside any source repository
	// mountPoints lists what is mounted now; tests replace it.
	mountPoints func() ([]string, error)
	// backoff waits before a retry of a failed removal; nil means no retries
	// (removalRetry). Tests replace it.
	backoff func(context.Context) error
	// directoryFirst makes Adopt choose the order of removeAdopted. Only Windows
	// does; tests set it.
	directoryFirst bool

	mu   sync.Mutex
	live map[*Handle]struct{}

	// registry is held while Git adds or removes a worktree: either command reads
	// the metadata of all others, which must not be half-written. A golden proof
	// (F1.4c) runs on a worker beside those of other nodes.
	registry sync.Locker

	// processes is what Remove ends first; nil ends nothing.
	processes Processes
}

// Handle is one isolated worktree. Its path is derived only from validated
// run and node-run identifiers.
type Handle struct {
	path      string
	src       Source
	runID     string
	nodeRunID string
	pointer   []byte // contents of the .git file Git wrote at creation
	metadata  string // canonical .git/worktrees/<id> that file named, in the source
	links     links  // what the metadata held when the handle was made
	// empty marks an adopted directory with nothing in it, which Git does not
	// know; initializing one that `git worktree add` was killed in and left locked.
	empty, initializing bool
	// restorePointer marks an adopted directory whose removal was cut off after
	// .git was deleted: Git removes it only with that file.
	restorePointer bool
	// before is set for an adopted worktree whose registration is removed last
	// (removeAdopted): the worktree root and the directory as Adopt found them.
	before *identities
	// missing marks one of these whose directory is gone and whose registration
	// is left.
	missing bool
	// registeredAs is the directory as the metadata of an adopted worktree
	// writes it.
	registeredAs string
}

// Path returns the absolute canonical worktree directory.
func (h *Handle) Path() string { return h.path }

// NewManager creates (or validates) the worktree root. It is private to the
// current user: mode 0700, on Windows an equivalent access list. An existing
// root must be just as private and a real directory, not a link.
func NewManager(root string) (*Manager, error) {
	return newManager(root, nil)
}

func newManager(root string, probe func(string) error) (*Manager, error) {
	if !filepath.IsAbs(root) || strings.ContainsAny(root, "\x00\n\r") {
		return nil, fail(CodeWorktreeRoot, "worktree root must be an absolute path", nil)
	}
	root = filepath.Clean(root)
	var setup rootSetup
	create := privatedir.MkdirAll
	if probe != nil {
		create = setup.createPrivate
	}
	if err := ensureRoot(root, create); err != nil {
		if cleanup := setup.rollback(); cleanup != nil {
			return nil, fail(CodeWorktreeRoot, "cannot prepare or clean up the worktree root", errors.Join(err, cleanup))
		}
		return nil, err
	}
	real, err := canonpath.Resolve(root)
	if err != nil {
		return nil, fail(CodeWorktreeRoot, "cannot resolve the worktree root", errors.Join(err, setup.rollback()))
	}
	if probe != nil {
		if err := probe(real); err != nil {
			return nil, linkProbeError(errors.Join(err, setup.rollback()))
		}
	}
	return &Manager{root: real, mountPoints: readMountPoints, backoff: removalRetry(runtime.GOOS), directoryFirst: runtime.GOOS == "windows", live: map[*Handle]struct{}{}, registry: &sync.Mutex{}}, nil
}

// ensureRoot creates a missing root private to the user and rejects a root that is
// not a private, real directory.
func ensureRoot(root string, create func(string) error) error {
	info, err := os.Lstat(root)
	switch {
	case os.IsNotExist(err):
		if err := create(root); err != nil {
			return fail(CodeWorktreeRoot, "cannot create the worktree root", err)
		}
		if info, err = os.Lstat(root); err != nil {
			return fail(CodeWorktreeRoot, "cannot inspect the worktree root", err)
		}
	case err != nil:
		return fail(CodeWorktreeRoot, "cannot inspect the worktree root", err)
	}
	return verifyRoot(root, info)
}

func verifyRoot(root string, info os.FileInfo) error {
	if canonpath.IsLink(info.Mode()) || !info.IsDir() {
		return fail(CodeWorktreeRoot, "worktree root must be a real directory, not a symlink, junction or file", nil)
	}
	return verifyPrivate(root, info)
}

// Root returns the canonical worktree root.
func (m *Manager) Root() string { return m.root }

// Create adds a detached linked worktree at src.BaseSHA. Preflight must have
// accepted the source first. No file is checked out while a filter driver is
// configured, in the source or for the new worktree.
func (m *Manager) Create(ctx context.Context, src Source, runID, nodeRunID string) (*Handle, error) {
	if err := m.validateCreate(src, runID, nodeRunID); err != nil {
		return nil, err
	}
	ctx = src.context(ctx)
	path := filepath.Join(m.root, directoryName(runID, nodeRunID))
	if redirected(m.root) {
		return nil, fail(CodeReplaced, "the worktree root directory was replaced and now leads somewhere else", nil)
	}
	if err := requireAbsent(path); err != nil {
		return nil, err
	}
	if err := m.addEmpty(ctx, src, path); err != nil {
		return nil, err
	}
	h, err := checkOut(ctx, src, path)
	if err != nil {
		return nil, m.discard(ctx, src, path, err)
	}
	h.runID, h.nodeRunID = runID, nodeRunID
	m.track(h)
	return h, nil
}

// track lets Remove accept h.
func (m *Manager) track(h *Handle) {
	m.mu.Lock()
	m.live[h] = struct{}{}
	m.mu.Unlock()
}

// addEmpty registers the worktree without writing its files, unless the source
// configures a filter driver.
func (m *Manager) addEmpty(ctx context.Context, src Source, path string) error {
	if err := rejectFilterDrivers(ctx, src.Root); err != nil {
		return err
	}
	m.registry.Lock()
	defer m.registry.Unlock()
	if _, err := gitstate.Run(ctx, src.Root, src.mutating(), "worktree", "add", "--quiet", "--no-checkout", "--detach", path, src.BaseSHA); err != nil {
		return fail(CodeCreate, createFailed, err)
	}
	return nil
}

// checkOut writes the files of the new worktree and returns its handle. The
// filter and Windows link checks run inside it first: a conditional include can
// give it a configuration that the source root does not have.
func checkOut(ctx context.Context, src Source, path string) (*Handle, error) {
	if err := rejectFilterDrivers(ctx, path); err != nil {
		return nil, err
	}
	if _, err := checkBaseSymlinks(ctx, path, src.BaseSHA); err != nil {
		return nil, err
	}
	if _, err := gitstate.Run(ctx, path, src.mutating(), "reset", "--quiet", "--hard", "--no-recurse-submodules"); err != nil {
		return nil, fail(CodeCreate, createFailed, err)
	}
	if canon, err := gitstate.CanonicalWorkspace(ctx, path); err != nil || canon != path {
		return nil, fail(CodeCreate, "the new worktree is not a usable Git worktree root", err)
	}
	pointer, err := readPointer(path)
	if err != nil {
		return nil, fail(CodeCreate, "cannot read the .git file of the new worktree", err)
	}
	metadata, err := metadataDir(path, pointer)
	if err != nil {
		return nil, fail(CodeCreate, "cannot find the Git directory of the new worktree", err)
	}
	h := &Handle{path: path, src: src, pointer: pointer, metadata: metadata}
	if h.links, err = readLinks(metadata); err != nil {
		return nil, fail(CodeCreate, "cannot read the Git directory of the new worktree", err)
	}
	return h, nil
}

// discard removes a worktree that Create could not finish: no unit has run in
// it, and the caller gets no handle to remove or report it with. It runs also
// when ctx was cancelled, bounded by the timeout of a mutating command. The
// failure that led here is returned; it names the path if the removal fails.
func (m *Manager) discard(ctx context.Context, src Source, path string, cause error) error {
	m.registry.Lock()
	defer m.registry.Unlock()
	_, err := gitstate.Run(context.WithoutCancel(ctx), src.Root, src.mutating(), "worktree", "remove", "--force", path)
	if err == nil {
		return cause
	}
	return annotate(errors.Join(cause, err), cause, "the unfinished worktree "+strconv.Quote(path)+" could not be removed; delete it yourself")
}

const createFailed = "git could not create the worktree (check free disk space and that the base commit still exists)"

func (m *Manager) validateCreate(src Source, runID, nodeRunID string) error {
	if err := validateID("run id", runID); err != nil {
		return fail(CodeInvalidInput, err.Error(), nil)
	}
	if err := validateID("node run id", nodeRunID); err != nil {
		return fail(CodeInvalidInput, err.Error(), nil)
	}
	if !shaPattern.MatchString(src.BaseSHA) || !filepath.IsAbs(src.Root) {
		return fail(CodeInvalidInput, "source was not produced by Preflight", nil)
	}
	if within(src.Root, m.root) {
		return fail(CodeWorktreeRoot, "worktree root must not be inside the source workspace", nil)
	}
	return nil
}

// requireAbsent refuses to reuse an existing worktree directory.
func requireAbsent(path string) error {
	_, err := os.Lstat(path)
	if err == nil {
		return fail(CodeCreate, "the worktree directory already exists; refusing to reuse it", nil)
	}
	if !os.IsNotExist(err) {
		return fail(CodeCreate, "cannot inspect the worktree directory", err)
	}
	return nil
}

// SnapshotResult describes the commit recorded for a unit.
type SnapshotResult struct {
	Commit       string
	ChangedPaths int // paths that differ from the base commit
}

// Snapshot records the worktree's current contents as a commit whose only
// parent is the base commit and stores it at ref. Ignored files are excluded.
// It never moves a branch. It refuses a worktree whose root or .git file was
// replaced, because staging there would write the source index. It trusts the
// worktree's Git metadata in the source's .git/worktrees: a process that made
// the index there a link to the source index still redirects the staging.
func (m *Manager) Snapshot(ctx context.Context, h *Handle, ref string) (SnapshotResult, error) {
	if err := m.requireLive(h); err != nil {
		return SnapshotResult{}, err
	}
	if err := validateRef(ref); err != nil {
		return SnapshotResult{}, fail(CodeInvalidInput, err.Error(), nil)
	}
	if err := h.CheckDirectory("."); err != nil {
		return SnapshotResult{}, err
	}
	ctx = h.src.context(ctx)
	tree, err := h.stageTree(ctx)
	if err != nil {
		return SnapshotResult{}, annotate(err, err, "the unit's work was not recorded: it is in its worktree, which is kept unless --retain-worktrees is never")
	}
	commit, err := h.src.commitTree(ctx, h.path, tree, "tarmind unit snapshot", h.src.BaseSHA)
	if err != nil {
		return SnapshotResult{}, err
	}
	if err := h.src.recordUnit(ctx, ref, commit); err != nil {
		return SnapshotResult{}, err
	}
	changed, err := countChanged(ctx, h.src.Root, h.src.BaseSHA, commit)
	if err != nil {
		return SnapshotResult{}, err
	}
	return SnapshotResult{Commit: commit, ChangedPaths: changed}, nil
}

// stageTree stages the contents of the worktree and returns their tree.
func (h *Handle) stageTree(ctx context.Context) (string, error) {
	write := h.src.stored()
	if err := h.stage(ctx, write, gitstate.RunOptions{Timeout: mutateTimeout}); err != nil {
		return "", err
	}
	tree, err := gitstate.Run(ctx, h.path, write, "write-tree")
	if err != nil {
		return "", fail(CodeSnapshot, "git could not write the worktree tree", err)
	}
	return strings.TrimSpace(string(tree.Stdout)), nil
}

// stage stages the contents of the worktree into the index that write and read
// name, and refuses what no unit may hold. Snapshot and Delivered both stage
// with it, so that they see the same files.
func (h *Handle) stage(ctx context.Context, write, read gitstate.RunOptions) error {
	// Staging runs a clean filter: one may have been configured since Preflight.
	if err := rejectFilterDrivers(ctx, h.path); err != nil {
		return err
	}
	if _, err := gitstate.Run(ctx, h.path, write, "add", "--all"); err != nil {
		return fail(CodeSnapshot, "git could not stage the worktree contents", err)
	}
	staged, err := gitstate.Run(ctx, h.path, read, "ls-files", "--stage", "-z")
	if err != nil {
		return fail(CodeSnapshot, "git could not list the worktree contents", err)
	}
	if hasGitlink(staged.Stdout) {
		return fail(CodeNestedRepo, "the unit's worktree contains a nested Git repository or submodule; remove it before the unit can be integrated", nil)
	}
	return rejectFilesBehindLinks(h.path, staged.Stdout)
}

// recordUnit points the unit's ref at its snapshot commit.
func (s Source) recordUnit(ctx context.Context, ref, commit string) error {
	if err := rejectSymbolicRef(ctx, s, CodeSnapshot, ref); err != nil {
		return err
	}
	if _, err := gitstate.Run(ctx, s.Root, s.mutating(), "update-ref", "--no-deref", ref, commit); err != nil {
		return fail(CodeSnapshot, "git could not record the unit ref", err)
	}
	return nil
}

// rejectFilesBehindLinks refuses staged files whose directory, below root, is a
// link: they lie outside the worktree. Git never follows a symlinked directory,
// but an agent can create a Windows junction, which Git may treat as a plain one.
func rejectFilesBehindLinks(root string, stage []byte) error {
	checked := map[string]bool{".": true}
	for _, entry := range strings.Split(string(stage), "\x00") {
		_, file, _ := strings.Cut(entry, "\t")
		for dir := path.Dir(file); !checked[dir]; dir = path.Dir(dir) {
			checked[dir] = true
			info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(dir)))
			if errors.Is(err, fs.ErrNotExist) {
				continue // removed since it was staged: not a link
			}
			if err != nil {
				return fail(CodeSnapshot, "cannot inspect a directory of the unit's worktree", err)
			}
			if canonpath.IsLink(info.Mode()) {
				return fail(CodeSnapshot, "the unit's worktree contains files behind a directory junction or symlink; remove the link before the unit can be integrated", nil)
			}
		}
	}
	return nil
}

// commitTree writes a commit object with the fixed identity and parents in dir,
// the source root or one of its worktrees. It creates no ref.
func (s Source) commitTree(ctx context.Context, dir, tree, message string, parents ...string) (string, error) {
	if !shaPattern.MatchString(tree) {
		return "", fail(CodeSnapshot, "git returned an unexpected tree id", nil)
	}
	args := append([]string{}, identityArgs...)
	args = append(args, "commit-tree", tree)
	for _, p := range parents {
		args = append(args, "-p", p)
	}
	args = append(args, "-m", message)
	res, err := gitstate.Run(ctx, dir, s.stored(), args...)
	if err != nil {
		return "", fail(CodeSnapshot, "git could not create the commit", err)
	}
	commit := strings.TrimSpace(string(res.Stdout))
	if !shaPattern.MatchString(commit) {
		return "", fail(CodeSnapshot, "git returned an unexpected commit id", nil)
	}
	return commit, nil
}

// countChanged counts the paths that differ between two commits.
func countChanged(ctx context.Context, dir, from, to string) (int, error) {
	paths, err := changedBetween(ctx, dir, from, to)
	return len(paths), err
}

// changedBetween lists the paths that differ between two tree-ish objects, in
// tree order. A rename lists both of its names.
func changedBetween(ctx context.Context, dir, from, to string) ([]string, error) {
	res, err := gitstate.Run(ctx, dir, gitstate.RunOptions{Timeout: mutateTimeout}.WithoutReplaceObjects(), "diff-tree", "--no-commit-id", "--no-renames", "--name-only", "-r", "-z", from, to)
	if err != nil {
		return nil, fail(CodeSnapshot, "git could not compare commits", err)
	}
	return nulList(res.Stdout), nil
}

// nulList splits NUL-terminated names.
func nulList(output []byte) []string {
	var names []string
	for _, name := range strings.Split(string(output), "\x00") {
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}

func (m *Manager) requireLive(h *Handle) error {
	if h == nil {
		return fail(CodeInvalidInput, "worktree handle is nil", nil)
	}
	m.mu.Lock()
	_, ok := m.live[h]
	m.mu.Unlock()
	if !ok {
		return fail(CodeInvalidInput, "worktree handle was not created by this manager or was already removed", nil)
	}
	return nil
}
