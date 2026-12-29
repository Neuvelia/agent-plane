package worktree

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Neuvelia/tarmind/internal/canonpath"
	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// inspectionConfig overrides the repository's settings that would hide a
// difference from an inspection or change what a commit's ancestors are. The
// settings for line endings and links stay the repository's: the checkout wrote
// the files with them, so without them an untouched file would look changed. No
// inspection command reads log.*, so none runs a signature program.
var inspectionConfig = []string{
	"-c", "core.ignoreCase=false", "-c", "core.fileMode=true", "-c", "core.safecrlf=false",
	"-c", "core.sparseCheckout=false", "-c", "core.untrackedCache=false", "-c", "core.splitIndex=false",
	"-c", "index.sparse=false", "-c", "add.ignoreErrors=false", "-c", "core.commitGraph=false",
}

// inspectionOptions are those of a read that decides what may be deleted.
func inspectionOptions() gitstate.RunOptions { return gitstate.OfflineOptions().WithoutGrafts() }

// inspect runs one read with inspectionConfig.
func inspect(ctx context.Context, dir string, options gitstate.RunOptions, args ...string) (gitstate.RunResult, error) {
	return gitstate.Run(ctx, dir, options, append(slices.Clone(inspectionConfig), args...)...)
}

// Listed is one linked worktree that the repository registers.
type Listed struct {
	Path string
	// Branch is the ref its HEAD names, empty when detached.
	Branch string
}

// Ref is one ref under refs/tarmind.
type Ref struct {
	Name, Commit string
	// Symref is the target of a symbolic ref, empty for a plain one.
	Symref string
}

// Survey is what a repository holds of runs: linked worktrees, the refs under
// refs/tarmind and every ref that a symbolic ref points to.
type Survey struct {
	// Root is a directory of the repository and Common its common Git
	// directory, both canonical.
	Root, Common string
	Worktrees    []Listed
	Refs         []Ref
	Targets      map[string]bool
	// Heads holds every ref that the HEAD of a worktree names, the main one
	// included.
	Heads map[string]bool
}

// CommonDir returns the canonical common Git directory of the repository that
// holds dir. It reads only.
func CommonDir(ctx context.Context, dir string) (string, error) {
	res, err := inspect(ctx, dir, inspectionOptions(), "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", fail(CodeWorkspace, "the directory is not in a Git repository that can be read", err)
	}
	common, err := canonpath.Resolve(strings.TrimSuffix(string(res.Stdout), "\n"))
	if err != nil {
		return "", fail(CodeWorkspace, "cannot resolve the Git directory of the repository", err)
	}
	return common, nil
}

// SurveyRepository reads, and changes nothing, what the repository that holds
// dir has of runs. The main worktree is not listed.
func SurveyRepository(ctx context.Context, dir string) (Survey, error) {
	root, err := Repository(ctx, dir)
	if err != nil {
		return Survey{}, err
	}
	s := Survey{Root: root}
	if s.Common, err = CommonDir(ctx, root); err != nil {
		return Survey{}, err
	}
	if err = s.readWorktrees(ctx); err != nil {
		return Survey{}, err
	}
	return s, s.readRefs(ctx)
}

func (s *Survey) readWorktrees(ctx context.Context) error {
	res, err := inspect(ctx, s.Root, inspectionOptions(), "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return fail(CodeWorkspace, "git could not list the worktrees of the repository", err)
	}
	s.Heads = map[string]bool{}
	// Records are separated by an empty field; the first one is the main worktree.
	for i, record := range strings.Split(string(res.Stdout), "\x00\x00") {
		w := listedOf(record)
		if w.Branch != "" {
			s.Heads[w.Branch] = true
		}
		if i > 0 && w.Path != "" {
			s.Worktrees = append(s.Worktrees, w)
		}
	}
	return nil
}

func listedOf(record string) Listed {
	var w Listed
	for _, field := range strings.Split(record, "\x00") {
		name, value, _ := strings.Cut(field, " ")
		switch name {
		case "worktree":
			w.Path = filepath.FromSlash(value)
		case "branch":
			w.Branch = value
		}
	}
	return w
}

func (s *Survey) readRefs(ctx context.Context) error {
	res, err := inspect(ctx, s.Root, inspectionOptions(), "for-each-ref", "--format=%(refname)%00%(objectname)%00%(symref)")
	if err != nil {
		return fail(CodeWorkspace, "git could not list the refs of the repository", err)
	}
	s.Targets = map[string]bool{}
	for _, line := range strings.Split(string(res.Stdout), "\n") {
		fields := strings.Split(line, "\x00")
		if len(fields) != 3 {
			continue
		}
		if fields[2] != "" {
			s.Targets[fields[2]] = true
		}
		if strings.HasPrefix(fields[0], refRoot) {
			s.Refs = append(s.Refs, Ref{Name: fields[0], Commit: fields[1], Symref: fields[2]})
		}
	}
	return nil
}

// RunOfRef returns the run ID of a ref that has a form this package writes.
func RunOfRef(name string) (runID string, ok bool) {
	if !refPattern.MatchString(name) {
		return "", false
	}
	runID, _, _ = strings.Cut(strings.TrimPrefix(name, refRoot), "/")
	return runID, true
}

// DirectoryName is the name of the worktree directory of a node run.
func DirectoryName(runID, nodeRunID string) string { return directoryName(runID, nodeRunID) }

// DirectoryPrefix starts the name of every worktree directory of a run.
const DirectoryPrefix = directoryPrefix

// refsThatDoNotHold are refs that are not a durable holder of a commit: a
// replacement, and the passing state of one worktree.
var refsThatDoNotHold = []string{"refs/replace/", "refs/bisect/", "refs/worktree/", "refs/rewritten/"}

// Holders reports whether a plain ref contains commit at all, and whether one
// outside refs/tarmind does.
func Holders(ctx context.Context, root, commit string) (any, outside bool, err error) {
	if !shaPattern.MatchString(commit) {
		return false, false, fail(CodeInvalidInput, "not a full commit id", nil)
	}
	res, err := inspect(ctx, root, inspectionOptions(), "for-each-ref", "--contains="+commit, "--format=%(refname)%00%(symref)")
	if err != nil {
		return false, false, fail(CodeWorkspace, "git could not tell which refs contain a commit", err)
	}
	for _, line := range strings.Split(string(res.Stdout), "\n") {
		name, symref, _ := strings.Cut(line, "\x00")
		if name == "" || symref != "" || holdsNothing(name) {
			continue
		}
		any = true
		outside = outside || !strings.HasPrefix(name, refRoot)
	}
	return any, outside, nil
}

func holdsNothing(ref string) bool {
	for _, prefix := range refsThatDoNotHold {
		if strings.HasPrefix(ref, prefix) {
			return true
		}
	}
	return false
}

// DeleteRef deletes a ref of a run while it still holds commit. It never
// follows a symbolic ref.
func DeleteRef(ctx context.Context, root, name, commit string) error {
	if err := validateRef(name); err != nil {
		return fail(CodeInvalidInput, err.Error(), nil)
	}
	if !shaPattern.MatchString(commit) {
		return fail(CodeInvalidInput, "not a full commit id", nil)
	}
	options := Source{}.mutating()
	if _, err := gitstate.Run(ctx, root, options, "update-ref", "--no-deref", "-d", name, commit); err != nil {
		return fail(CodeRemove, "git could not delete the ref; it may have changed, or a lock file of the repository is in the way", err)
	}
	return nil
}
