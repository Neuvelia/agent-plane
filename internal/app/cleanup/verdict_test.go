package cleanup

import "testing"

// roadmap: F3.1-AC4
func TestOnlyAFinishedRunWithNothingAliveIsRemovedFrom(t *testing.T) {
	cases := []struct {
		run    Run
		reason Reason
	}{
		{Run{State: RunStateUnknown}, RunUnknown},
		{Run{State: RunStateRunning}, RunRunning},
		{Run{State: RunStateInterrupted}, RunInterrupted},
		{Run{State: RunStateUnreadable}, RunUnreadable},
		{Run{}, RunUnreadable},
		{Run{State: RunStateFinished, Alive: true}, Processes},
	}
	for _, tc := range cases {
		verdict, ok := tc.run.Block()
		if ok || verdict.State != Kept || verdict.Reason != tc.reason || verdict.Removable(true) {
			t.Errorf("%+v: %+v ok=%v, want %s", tc.run, verdict, ok, tc.reason)
		}
	}
	if _, ok := (Run{State: RunStateFinished}).Block(); !ok {
		t.Error("a finished run is blocked")
	}
}

// roadmap: F3.1-AC5
func TestContentHeldNowhereElseNeedsTheFlag(t *testing.T) {
	cases := []struct {
		verdict       Verdict
		state         State
		reason        Reason
		plain, withIt bool
	}{
		{JudgeWorktree(Worktree{Empty: true}), Removable, Empty, true, true},
		{JudgeWorktree(Worktree{}), Removable, Unchanged, true, true},
		{JudgeWorktree(Worktree{Integrated: true}), Removable, Integrated, true, true},
		{JudgeWorktree(Worktree{Deleted: true, Partial: true}), Removable, Unchanged, true, true},
		{JudgeWorktree(Worktree{Deleted: true}), Unintegrated, Uncommitted, false, true},
		{JudgeWorktree(Worktree{Changed: true, Partial: true}), Unintegrated, Uncommitted, false, true},
		{JudgeWorktree(Worktree{Unreferenced: 1}), Unintegrated, UnreferencedCommits, false, true},
		{JudgeWorktree(Worktree{Unfamiliar: []string{"x"}}), Kept, NotInspectable, false, false},
		{JudgeRef(Ref{Expected: true, Contained: true}), Removable, Contained, true, true},
		{JudgeRef(Ref{Expected: true}), Unintegrated, NotContained, false, true},
		{JudgeRef(Ref{Expected: true, Contained: true, CheckedOut: true}), Kept, CheckedOut, false, false},
		{JudgeRef(Ref{Expected: true, Contained: true, Moved: true}), Kept, ChangedRef, false, false},
		{JudgeRef(Ref{Expected: true, Contained: true, Symbolic: true}), Kept, Symbolic, false, false},
		{JudgeRef(Ref{Contained: true}), Kept, UnexpectedName, false, false},
	}
	for i, tc := range cases {
		v := tc.verdict
		if v.State != tc.state || v.Reason != tc.reason || v.Removable(false) != tc.plain || v.Removable(true) != tc.withIt {
			t.Errorf("case %d: %+v", i, v)
		}
	}
}
