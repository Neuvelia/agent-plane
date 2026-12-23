package orphans

import "slices"

// SkipReason says why a recorded process is not signalled.
type SkipReason string

// The reasons an entry is left alone.
const (
	// SkipNotConfirmed: the entry is not proven to be a process of this run.
	SkipNotConfirmed SkipReason = "not_confirmed"
	// SkipRunnerNotOver: the runner of its segment may still exist.
	SkipRunnerNotOver SkipReason = "runner_not_over"
	// SkipProtectedGroup: the group of the command itself or of its parent.
	SkipProtectedGroup SkipReason = "own_or_parent_group"
)

// Target is one process group to terminate, with every entry that names it.
type Target struct {
	// Leader is the recorded leader: its pid is the group, and Start its start.
	Leader  Identity
	Entries []EntryReport
}

// Skipped is a listed entry that is left alone.
type Skipped struct {
	Entry  EntryReport
	Reason SkipReason
}

// Selection is what may be signalled and what may not (ADR-0083 decision 5).
type Selection struct {
	// RunnerAlive means that a runner of the run exists: then nothing is selected.
	RunnerAlive bool
	Targets     []Target
	// Skipped holds every other entry that is not gone.
	Skipped []Skipped
}

// Select picks the groups an explicit termination may signal: confirmed entries
// whose own runner is over, outside the protected groups, one target per group.
// It reads the classification only and changes nothing.
func Select(segments []SegmentReport, protected []int) Selection {
	if HasLiveRunner(segments) {
		return Selection{RunnerAlive: true}
	}
	var selection Selection
	targets := map[Identity]int{}
	for _, segment := range segments {
		for _, e := range segment.Entries {
			if e.State == Gone {
				continue
			}
			if reason := skipReason(segment.Runner, e, protected); reason != "" {
				selection.Skipped = append(selection.Skipped, Skipped{Entry: e, Reason: reason})
				continue
			}
			leader := Identity{PID: e.PID, Start: e.Start}
			index, known := targets[leader]
			if !known {
				index = len(selection.Targets)
				targets[leader] = index
				selection.Targets = append(selection.Targets, Target{Leader: leader})
			}
			selection.Targets[index].Entries = append(selection.Targets[index].Entries, e)
		}
	}
	return selection
}

func skipReason(runner RunnerState, e EntryReport, protected []int) SkipReason {
	switch {
	case e.State != Confirmed:
		return SkipNotConfirmed
	case runner != RunnerOver:
		return SkipRunnerNotOver
	case slices.Contains(protected, e.PID):
		return SkipProtectedGroup
	}
	return ""
}
