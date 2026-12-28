package worktree

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Neuvelia/tarmind/internal/canonpath"
	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// RunRefs is what a resume sees of the refs of a run in the source repository
// (F3.3 FR2, FR6).
type RunRefs struct {
	// Ref is the name of the integration ref.
	Ref string
	// Tip is the commit of the integration ref; empty when there is no such ref.
	Tip        string
	TipParents []string
	// UnitTips maps a node ID to the commit of its unit ref.
	UnitTips map[string]string
	// Problem says why the integration history cannot be used at all;
	// BlockedUnits why a node cannot write its unit ref. Both are safe to show.
	Problem      string
	BlockedUnits map[string]string
}

// ReadRefs reads, and changes nothing, the integration ref of the run and the
// unit refs of nodeIDs. The ref names are computed from the IDs. root is the
// source repository the log records and baseSHA its base commit; both are
// untrusted and checked.
func ReadRefs(ctx context.Context, root, runID, baseSHA string, nodeIDs []string) (RunRefs, error) {
	refs := RunRefs{UnitTips: map[string]string{}, BlockedUnits: map[string]string{}}
	integrated, err := IntegratedRef(runID)
	if err != nil {
		return refs, err
	}
	refs.Ref = integrated
	common, problem := recordedRepository(ctx, root, baseSHA)
	if problem != "" {
		refs.Problem = problem
		return refs, nil
	}
	if refs.Problem, err = blocked(ctx, root, common, integrated); err != nil || refs.Problem != "" {
		return refs, err
	}
	if refs.Tip, refs.TipParents, err = readCommit(ctx, root, integrated); err != nil {
		return refs, err
	}
	for _, id := range nodeIDs {
		if err := refs.readUnit(ctx, unitQuery{root: root, common: common, runID: runID, nodeID: id}); err != nil {
			return refs, err
		}
	}
	return refs, nil
}

// recordedRepository returns the common Git directory of root, or why root is no
// longer the repository the run started in.
func recordedRepository(ctx context.Context, root, baseSHA string) (common, problem string) {
	canon, err := gitstate.CanonicalWorkspace(ctx, root)
	if err != nil || canon != root || !shaPattern.MatchString(baseSHA) {
		return "", "the source repository of the run no longer exists where the log records it"
	}
	if !hasCommit(ctx, root, baseSHA) {
		return "", "the base commit of the run no longer exists in the source repository"
	}
	res, err := gitstate.Run(ctx, root, gitstate.OfflineOptions(), "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err == nil {
		common, err = canonpath.Resolve(strings.TrimSuffix(string(res.Stdout), "\n"))
	}
	if err != nil {
		return "", "the Git directory of the source repository cannot be found"
	}
	return common, ""
}

// blocked says why ref must not be written: a lock file, which only its owner or
// the operator may remove, or a symbolic ref, through which a write would move
// another ref.
func blocked(ctx context.Context, root, common, ref string) (string, error) {
	lock := filepath.Join(common, filepath.FromSlash(ref)+".lock")
	_, err := os.Lstat(lock)
	if err == nil {
		return "the lock file " + strconv.Quote(lock) + " exists; make sure that no Git process is using the repository, " +
			"then delete the file yourself and repeat the command", nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", fail(CodeWorkspace, "cannot look for a lock file of a ref of the run", err)
	}
	_, err = gitstate.Run(ctx, root, gitstate.OfflineOptions(), "symbolic-ref", "--quiet", ref)
	switch {
	case err == nil:
		return ref + " is a symbolic ref, which the runner never creates; check where it points and delete it yourself", nil
	case isGitExit(err, 1):
		return "", nil
	}
	return "", fail(CodeWorkspace, "cannot inspect a ref of the run", err)
}

// readCommit returns the object ref points to and its parents, both empty when
// there is no such ref.
func readCommit(ctx context.Context, root, ref string) (string, []string, error) {
	res, err := gitstate.Run(ctx, root, gitstate.OfflineOptions(), "rev-parse", "--verify", "--quiet", ref)
	if isGitExit(err, 1) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, fail(CodeIntegrate, "git could not read a ref of the run", err)
	}
	line, err := gitstate.Run(ctx, root, gitstate.OfflineOptions(), "rev-list", "--parents", "--max-count=1", strings.TrimSpace(string(res.Stdout)), "--")
	if err != nil {
		return "", nil, fail(CodeIntegrate, "git could not read the commit of a ref of the run", err)
	}
	ids := strings.Fields(string(line.Stdout))
	if len(ids) == 0 || !shaPattern.MatchString(ids[0]) {
		return "", nil, fail(CodeIntegrate, "a ref of the run does not point to a commit", nil)
	}
	return ids[0], ids[1:], nil
}

type unitQuery struct{ root, common, runID, nodeID string }

func (r *RunRefs) readUnit(ctx context.Context, q unitQuery) error {
	ref, err := UnitRef(q.runID, q.nodeID)
	if err != nil {
		return err
	}
	problem, err := blocked(ctx, q.root, q.common, ref)
	if err != nil || problem != "" {
		if problem != "" {
			r.BlockedUnits[q.nodeID] = problem
		}
		return err
	}
	tip, _, err := readCommit(ctx, q.root, ref)
	if tip != "" {
		r.UnitTips[q.nodeID] = tip
	}
	return err
}

// ResetIntegration moves the integration ref of a run from the commit from back
// to the commit to with a compare-and-swap, or deletes it when to is empty. It
// writes nothing when the ref is no longer at from, and never follows a
// symbolic ref.
func (*Manager) ResetIntegration(ctx context.Context, src Source, tipRef, from, to string) error {
	if err := validateRef(tipRef); err != nil || !strings.HasSuffix(tipRef, "/integrated") {
		return fail(CodeInvalidInput, "tip ref must be a run's integrated ref", nil)
	}
	if !shaPattern.MatchString(from) || to != "" && !shaPattern.MatchString(to) {
		return fail(CodeInvalidInput, "the commits of the reset are not full commit ids", nil)
	}
	args := []string{"update-ref", "--no-deref", tipRef, to, from}
	if to == "" {
		args = []string{"update-ref", "--no-deref", "-d", tipRef, from}
	}
	if _, err := gitstate.Run(src.context(ctx), src.Root, src.mutating(), args...); err != nil {
		return fail(CodeIntegrate, "git could not reset the integration ref; a lock file of the repository, such as packed-refs.lock, may be in the way", err)
	}
	return nil
}
