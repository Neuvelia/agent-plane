package worktree

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Neuvelia/tarmind/internal/canonpath"
	"github.com/Neuvelia/tarmind/internal/gitstate"
	"github.com/Neuvelia/tarmind/internal/proctree"
)

const (
	minGitMajor = 2
	minGitMinor = 38
	// Preflight inspects a possibly large repository once per run; the default
	// five seconds of gitstate.Run would be too tight for status and ls-files.
	preflightTimeout = 60 * time.Second
)

// Source is the immutable description of the repository an isolated run starts
// from. BaseSHA is resolved once and used by every worktree of the run.
type Source struct {
	Root    string // canonical absolute path of the source worktree root
	BaseSHA string // full commit id of HEAD at preflight time
	// LineEndings are the user's effective settings, read once so that source and
	// worktrees see the same conversion. Empty except on Windows.
	LineEndings gitstate.LineEndings
	// Recorder is told about the Git processes that change something for the
	// unit this value is passed for (ADR-0083). The caller sets it per unit;
	// Preflight leaves it nil, which records nothing. A Handle keeps the one of
	// its Create for Snapshot and Remove.
	Recorder       proctree.Recorder
	needsLinkProbe bool // consumed by OpenManager before the run starts
}

// context makes every Git call under ctx use the source's line endings.
func (s Source) context(ctx context.Context) context.Context {
	return gitstate.WithLineEndings(ctx, s.LineEndings)
}

// mutating are the options of a Git command that changes something: every such
// command is run with them, and only such a command, so that it is recorded.
func (s Source) mutating() gitstate.RunOptions {
	return gitstate.RunOptions{Timeout: mutateTimeout, Recorder: s.Recorder}
}

// stored are the mutating options of the merge, commit and staging steps of a
// unit: Git reads the objects as they are stored, not through refs/replace.
func (s Source) stored() gitstate.RunOptions { return s.mutating().WithoutReplaceObjects() }

var gitVersionPattern = regexp.MustCompile(`git version (\d+)\.(\d+)`)
var shaPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// checkGitVersion enforces the `merge-tree --write-tree` requirement.
func checkGitVersion(output string) error {
	m := gitVersionPattern.FindStringSubmatch(output)
	if m == nil {
		return fail(CodeGitVersion, "cannot determine the Git version; Git 2.38 or newer is required", nil)
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	if major < minGitMajor || (major == minGitMajor && minor < minGitMinor) {
		return fail(CodeGitVersion, fmt.Sprintf("Git %d.%d is too old; Git 2.38 or newer is required for workspace isolation", major, minor), nil)
	}
	return nil
}

// Preflight validates the source repository and worktree root before a run
// starts and resolves the base commit. It changes nothing on disk.
func Preflight(ctx context.Context, sourceWorkspace, worktreeRoot string) (Source, error) {
	return preflight(ctx, sourceWorkspace, worktreeRoot, baseRules{unusable: rejectUnusableSource("HEAD")})
}

// PreflightAt is Preflight for a resumed run (F3.3): the same checks, but the
// run keeps the base commit its first process resolved, whatever HEAD is now.
// That commit must still exist.
func PreflightAt(ctx context.Context, sourceWorkspace, worktreeRoot, baseSHA string) (Source, error) {
	if !shaPattern.MatchString(baseSHA) {
		return Source{}, fail(CodeInvalidInput, "the recorded base commit is not a full commit id", nil)
	}
	return preflight(ctx, sourceWorkspace, worktreeRoot, baseRules{baseSHA: baseSHA, unusable: rejectUnusableSource("the base commit of the run")})
}

// baseRules is what differs between the kinds of preflight.
type baseRules struct {
	baseSHA string // empty takes HEAD as the base commit
	// unusable refuses a source by its contents or configuration.
	unusable func(ctx context.Context, root string) error
	// caseRules asks the volume of a directory; nil is volumeCaseRules.
	caseRules func(dir string) (caseRules, error)
}

func preflight(ctx context.Context, sourceWorkspace, worktreeRoot string, rules baseRules) (Source, error) {
	root, err := preflightSourceRoot(ctx, sourceWorkspace)
	if err != nil {
		return Source{}, err
	}
	location, err := checkWorktreeRoot(root, worktreeRoot, verifyVolume)
	if err != nil {
		return Source{}, err
	}
	lineEndings, err := gitstate.EffectiveLineEndings(ctx, root)
	if err != nil {
		return Source{}, fail(CodeWorkspace, "cannot read your Git line-ending settings; check core.autocrlf and core.eol with git config --show-origin", err)
	}
	ctx = gitstate.WithLineEndings(ctx, lineEndings)
	if err := rejectSubmodules(ctx, root); err != nil {
		return Source{}, err
	}
	sha, err := baseCommit(ctx, root, rules.baseSHA)
	if err != nil {
		return Source{}, err
	}
	names, err := rootCaseRules(location, rules.caseRules)
	if err != nil {
		return Source{}, err
	}
	if err := checkBasePaths(ctx, Source{Root: root, BaseSHA: sha}, location.path, names); err != nil {
		return Source{}, err
	}
	links, err := checkBaseSymlinks(ctx, root, sha)
	if err != nil {
		return Source{}, err
	}
	// A path that cannot be checked out can itself make status look dirty.
	if err := rules.unusable(ctx, root); err != nil {
		return Source{}, err
	}
	return Source{Root: root, BaseSHA: sha, LineEndings: lineEndings, needsLinkProbe: links}, nil
}

// rejectUnusableSource refuses a source that worktrees of HEAD would not
// faithfully reproduce, or whose checkout would run commands. from names the
// base commit.
func rejectUnusableSource(from string) func(ctx context.Context, root string) error {
	return func(ctx context.Context, root string) error {
		// Before rejectDirtyTracked: `status` runs the clean filter of any file
		// whose stat data changed.
		if err := rejectDrivers(ctx, root); err != nil {
			return err
		}
		return rejectDirtyTracked(ctx, root, from)
	}
}

func preflightSourceRoot(ctx context.Context, sourceWorkspace string) (string, error) {
	root, err := gitstate.CanonicalWorkspace(ctx, sourceWorkspace)
	if err != nil {
		return "", fail(CodeWorkspace, "source workspace must be the root of a non-bare Git worktree with a committed HEAD", err)
	}
	if canonpath.IsNetwork(root) {
		return "", fail(CodeWorkspace, "source workspace must be on a local drive, not a network share", nil)
	}
	version, err := gitstate.Run(ctx, root, gitstate.RunOptions{}, "--version")
	if err != nil {
		return "", fail(CodeGitVersion, "cannot run git from PATH; Git 2.38 or newer is required", err)
	}
	if err := checkGitVersion(string(version.Stdout)); err != nil {
		return "", err
	}
	return root, nil
}

// baseCommit is recorded when that commit exists, else what HEAD points to.
func baseCommit(ctx context.Context, root, recorded string) (string, error) {
	if recorded != "" {
		if !hasCommit(ctx, root, recorded) {
			return "", fail(CodeWorkspace, "the base commit of the run no longer exists in the source repository", nil)
		}
		if err := rejectRecordedSubmodules(ctx, root, recorded); err != nil {
			return "", err
		}
		return recorded, nil
	}
	head, err := gitstate.Run(ctx, root, gitstate.RunOptions{}, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", fail(CodeWorkspace, "cannot resolve HEAD to a commit", err)
	}
	sha := strings.TrimSpace(string(head.Stdout))
	if !shaPattern.MatchString(sha) {
		return "", fail(CodeWorkspace, "HEAD did not resolve to a full commit id", nil)
	}
	return sha, nil
}

func hasCommit(ctx context.Context, root, sha string) bool {
	_, err := gitstate.Run(ctx, root, gitstate.OfflineOptions(), "cat-file", "-e", sha+"^{commit}")
	return err == nil
}

// rootCaseRules asks about the deepest existing directory of the worktree
// root. The source's core.ignorecase is not used: the source can be on another
// volume (ADR-0082 §5).
func rootCaseRules(root rootLocation, ask func(string) (caseRules, error)) (caseRules, error) {
	if ask == nil {
		ask = volumeCaseRules
	}
	rules, err := ask(root.ancestor)
	if err != nil {
		return caseRules{}, fail(CodeWorktreeRoot, "cannot ask whether the volume of the worktree root tells names apart by case; choose another one with --worktree-root", err)
	}
	return rules, nil
}

// checkBasePaths lists the paths of the base commit and checks them, where
// this system or the volume of the worktree root has a rule about them.
func checkBasePaths(ctx context.Context, src Source, worktreeRoot string, names caseRules) error {
	if maxPathUnits == 0 && names.fold == nil {
		return nil
	}
	files, err := gitstate.Run(ctx, src.Root, gitstate.RunOptions{Timeout: preflightTimeout}, "ls-tree", "-r", "-z", "--name-only", src.BaseSHA)
	if err != nil {
		return fail(CodeWorkspace, "cannot list the files of the base commit", err)
	}
	return checkTreePaths(string(files.Stdout), worktreeRoot, names, maxPathUnits)
}

// checkTreePaths checks NUL separated tree paths in the order of ADR-0082 §5:
// that Windows can check them out, that no two are one on the volume, and that
// they fit below the worktree root. maxUnits is 0 on a system without Windows
// names and a path limit.
func checkTreePaths(paths, worktreeRoot string, names caseRules, maxUnits int) error {
	if maxUnits > 0 {
		if err := checkRepresentablePaths(paths); err != nil {
			return err
		}
	}
	if err := checkCaseCollisions(paths, names); err != nil {
		return err
	}
	if maxUnits > 0 {
		return checkPathLength(worktreeRoot, paths, maxUnits)
	}
	return nil
}

// checkWorktreeRoot requires an absolute root that, once symlinks are resolved
// (even for a root that does not exist yet), lies outside the source. A
// worktree nested in the source would be observed by F1.8 snapshots and by the
// source guard as the agent's own changes. It returns where the root resolves.
func checkWorktreeRoot(sourceRoot, worktreeRoot string, probe func(string) error) (rootLocation, error) {
	if err := probe(sourceRoot); err != nil {
		return rootLocation{}, fail(CodeWorkspace, "cannot verify the source workspace is on a local NTFS or ReFS volume; choose a checkout on one", err)
	}
	if !filepath.IsAbs(worktreeRoot) || strings.ContainsAny(worktreeRoot, "\x00\n\r") {
		return rootLocation{}, fail(CodeWorktreeRoot, "worktree root must be an absolute path", nil)
	}
	location, err := resolveLoose(filepath.Clean(worktreeRoot))
	if err != nil {
		return rootLocation{}, fail(CodeWorktreeRoot, "cannot resolve the worktree root", err)
	}
	resolved := location.path
	if canonpath.IsNetwork(resolved) {
		return rootLocation{}, fail(CodeWorktreeRoot, "worktree root must be on a local drive, not a network share", nil)
	}
	if err := probe(location.ancestor); err != nil {
		return rootLocation{}, fail(CodeWorktreeRoot, "cannot verify the worktree root is on a local NTFS or ReFS volume; choose one with --worktree-root", err)
	}
	if within(sourceRoot, resolved) {
		return rootLocation{}, fail(CodeWorktreeRoot, "worktree root must not be inside the source workspace; choose a directory outside the repository", nil)
	}
	return location, nil
}

type rootLocation struct {
	path     string
	ancestor string // canonical deepest existing directory, possibly the root itself
}

// resolveLoose resolves symlinks in the longest existing prefix of path and
// appends the remainder, so a root that has not been created yet is judged by
// where it would really end up.
func resolveLoose(path string) (rootLocation, error) {
	rest := ""
	current := path
	for {
		_, err := os.Lstat(current)
		if err == nil {
			real, err := canonpath.Resolve(current)
			if err != nil {
				return rootLocation{}, err
			}
			return rootLocation{path: filepath.Join(real, rest), ancestor: real}, nil
		}
		if !os.IsNotExist(err) {
			return rootLocation{}, err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return rootLocation{}, fmt.Errorf("no existing ancestor of %q", path)
		}
		rest = filepath.Join(filepath.Base(current), rest)
		current = parent
	}
}

// within compares canonical paths (canonpath.Resolve), so it needs no case
// folding on Windows.
func within(parent, child string) bool {
	if child == parent {
		return true
	}
	return strings.HasPrefix(child, strings.TrimSuffix(parent, string(filepath.Separator))+string(filepath.Separator))
}

// On resume the current index need not describe the tree Create will check out.
func rejectRecordedSubmodules(ctx context.Context, root, recorded string) error {
	modes, err := gitstate.Run(ctx, root, gitstate.RunOptions{Timeout: preflightTimeout},
		"ls-tree", "-r", "-z", "--format=%(objectmode)", recorded)
	if err != nil {
		return fail(CodeWorkspace, "cannot inspect the recorded base commit for submodules", err)
	}
	for mode := range strings.SplitSeq(string(modes.Stdout), "\x00") {
		if mode == "160000" {
			return fail(CodeSubmodule, "the recorded base commit contains submodules; workspace isolation does not support them", nil)
		}
	}
	return nil
}

func rejectSubmodules(ctx context.Context, root string) error {
	res, err := gitstate.Run(ctx, root, gitstate.RunOptions{Timeout: preflightTimeout}, "ls-files", "--stage", "-z")
	if err != nil {
		return fail(CodeWorkspace, "cannot list tracked files in the source workspace", err)
	}
	if hasGitlink(res.Stdout) {
		return fail(CodeSubmodule, "the source repository contains submodules; workspace isolation does not support them", nil)
	}
	return nil
}

// hasGitlink reports a mode-160000 entry in `ls-files --stage -z` output.
func hasGitlink(stage []byte) bool {
	for _, entry := range strings.Split(string(stage), "\x00") {
		if strings.HasPrefix(entry, "160000 ") {
			return true
		}
	}
	return false
}

func rejectDirtyTracked(ctx context.Context, root, from string) error {
	res, err := gitstate.Run(ctx, root, gitstate.RunOptions{Timeout: preflightTimeout}, "status", "--porcelain=v1", "-z", "--untracked-files=no")
	if err != nil {
		return fail(CodeWorkspace, "cannot read the source workspace status", err)
	}
	var paths []string
	for _, entry := range strings.Split(string(res.Stdout), "\x00") {
		if len(entry) > 3 {
			paths = append(paths, entry[3:])
		}
	}
	if len(paths) == 0 {
		return nil
	}
	sort.Strings(paths)
	shown := paths
	if len(shown) > 5 {
		shown = shown[:5]
	}
	quoted := make([]string, len(shown))
	for i, p := range shown {
		quoted[i] = strconv.Quote(p)
	}
	more := ""
	if len(paths) > len(shown) {
		more = fmt.Sprintf(" and %d more", len(paths)-len(shown))
	}
	return fail(CodeDirtyTracked, fmt.Sprintf("the source workspace has uncommitted changes to tracked files (%s%s); commit or stash them, because isolated worktrees start from %s and would not contain them", strings.Join(quoted, ", "), more, from), nil)
}
