package cleanup

import "strings"

// State says what may be done with an item.
type State string

// The states of an item. Removed and Failed are results of a removal.
const (
	Removable    State = "removable"
	Unintegrated State = "unintegrated"
	Kept         State = "kept"
	Removed      State = "removed"
	Failed       State = "failed"
)

// Reason is why an item has its state. The vocabulary is closed.
type Reason string

// The reasons of the spec "F3.1-worktree-cleanup".
const (
	Integrated          Reason = "integrated"
	Unchanged           Reason = "unchanged"
	Empty               Reason = "empty"
	Contained           Reason = "contained"
	Uncommitted         Reason = "uncommitted"
	UnreferencedCommits Reason = "unreferenced_commits"
	NotContained        Reason = "not_contained"
	RunRunning          Reason = "run_running"
	RunInterrupted      Reason = "run_interrupted"
	RunUnreadable       Reason = "run_unreadable"
	RunUnknown          Reason = "run_unknown"
	Processes           Reason = "processes"
	OtherRepository     Reason = "other_repository"
	Moved               Reason = "moved"
	NotProven           Reason = "not_proven"
	DirectoryMissing    Reason = "directory_missing"
	NotInspectable      Reason = "not_inspectable"
	CheckedOut          Reason = "checked_out"
	Symbolic            Reason = "symbolic"
	UnexpectedName      Reason = "unexpected_name"
	ChangedRef          Reason = "changed_ref"
)

// Verdict is the decision about one item. Detail is for a person.
type Verdict struct {
	State  State
	Reason Reason
	Detail string
}

// Removable reports whether a removal may take the item. includeUnintegrated
// adds content that is held nowhere else; it never adds anything else.
func (v Verdict) Removable(includeUnintegrated bool) bool {
	return v.State == Removable || includeUnintegrated && v.State == Unintegrated
}

// Keep is the verdict of an item that is not removed.
func Keep(reason Reason, detail string) Verdict {
	return Verdict{State: Kept, Reason: reason, Detail: detail}
}

// RunState is what the store knows about a run.
type RunState string

// The states of a run.
const (
	RunStateRunning     RunState = "running"
	RunStateInterrupted RunState = "interrupted"
	RunStateFinished    RunState = "finished"
	RunStateUnreadable  RunState = "unreadable"
	RunStateUnknown     RunState = "unknown"
)

// Run is what was observed about the run an item belongs to.
type Run struct {
	State RunState
	// Alive says that a runner or process of the run may still be running.
	Alive bool
}

// Block is the verdict that the run alone forces, and ok when it forces none:
// only a finished run with nothing left alive is removed from.
func (r Run) Block() (Verdict, bool) {
	switch {
	case r.State == RunStateUnknown:
		return Keep(RunUnknown, "no run of this store records it"), false
	case r.State == RunStateRunning:
		return Keep(RunRunning, "the run is running"), false
	case r.State == RunStateInterrupted:
		return Keep(RunInterrupted, "the run is interrupted; `runs resume` may need it"), false
	case r.State != RunStateFinished:
		return Keep(RunUnreadable, "the log of the run cannot be used"), false
	case r.Alive:
		return Keep(Processes, "a runner or process of the run may still be alive; see `runs orphans`"), false
	}
	return Verdict{}, true
}

// Worktree is what was observed inside a proven worktree.
type Worktree struct {
	// Empty is an empty directory that Git does not know.
	Empty bool
	// Unfamiliar names entries of the worktree's Git directory that this
	// command does not know.
	Unfamiliar []string
	// Changed says that files were added, modified or ignored, or that the
	// index differs from what was recorded.
	Changed bool
	// Deleted says that files of the recorded commit are missing, and Partial
	// that an interrupted add or removal explains that.
	Deleted, Partial bool
	// Unreferenced counts commits of the worktree that no ref holds.
	Unreferenced int
	// Integrated says that the comparison was with an integrated unit, and
	// View that it was with the view commit the worktree started from.
	Integrated, View bool
}

// JudgeWorktree decides about a worktree of a finished run.
func JudgeWorktree(w Worktree) Verdict {
	switch {
	case w.Empty:
		return Verdict{Removable, Empty, "an empty directory"}
	case len(w.Unfamiliar) > 0:
		return Keep(NotInspectable, "its Git directory holds "+strings.Join(w.Unfamiliar, ", ")+", which this command does not know")
	case w.Changed || w.Deleted && !w.Partial:
		return Verdict{Unintegrated, Uncommitted, "it holds changes (modified, untracked or ignored files, or index entries) that were never integrated"}
	case w.Unreferenced > 0:
		return Verdict{Unintegrated, UnreferencedCommits, "it holds commits that no ref contains"}
	case w.Integrated:
		return Verdict{Removable, Integrated, "its files are those of the integrated unit"}
	case w.View:
		return Verdict{Removable, Unchanged, "it holds nothing but the view it was made from"}
	}
	return Verdict{Removable, Unchanged, "it holds nothing but the base commit"}
}

// Ref is what was observed about a ref under a run's namespace.
type Ref struct {
	Symbolic, CheckedOut bool
	// Expected says that the run would write a ref of this name.
	Expected bool
	// Moved says that the log records commits for the ref and it holds none of
	// them.
	Moved bool
	// Contained says that a ref outside refs/tarmind holds the commit.
	Contained bool
}

// JudgeRef decides about a ref of a finished run.
func JudgeRef(r Ref) Verdict {
	switch {
	case r.Symbolic:
		return Keep(Symbolic, "it is a symbolic ref, which the runner never creates")
	case !r.Expected:
		return Keep(UnexpectedName, "the run would not write a ref of this name")
	case r.Moved:
		return Keep(ChangedRef, "it is not at a commit the run recorded")
	case r.CheckedOut:
		return Keep(CheckedOut, "it is checked out, or a symbolic ref points to it")
	case r.Contained:
		return Verdict{Removable, Contained, "another ref contains its commit"}
	}
	return Verdict{Unintegrated, NotContained, "no ref outside refs/tarmind contains its commit"}
}
