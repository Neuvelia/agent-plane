package orphans

import (
	"reflect"
	"testing"
)

func confirmed(number uint64, pid int) EntryReport {
	return EntryReport{Number: number, State: Confirmed, PID: pid, Start: 7}
}

func over(entries ...EntryReport) SegmentReport {
	return SegmentReport{Runner: RunnerOver, Entries: entries}
}

func TestOnlyConfirmedEntriesAreTargets(t *testing.T) {
	for _, state := range []EntryState{LeaderGone, OtherBoot, Unidentified, Unverifiable} {
		e := confirmed(1, 200)
		e.State = state
		got := Select([]SegmentReport{over(e)}, nil)
		if len(got.Targets) != 0 || len(got.Skipped) != 1 || got.Skipped[0].Reason != SkipNotConfirmed {
			t.Errorf("%s: %+v", state, got)
		}
	}
	gone := confirmed(1, 200)
	gone.State = Gone
	if got := Select([]SegmentReport{over(gone)}, nil); len(got.Targets)+len(got.Skipped) != 0 {
		t.Errorf("gone: %+v", got)
	}
}

func TestAConfirmedEntryNeedsItsOwnRunnerToBeOver(t *testing.T) {
	unverifiable := SegmentReport{Runner: RunnerUnverifiable, Entries: []EntryReport{confirmed(1, 200)}}
	got := Select([]SegmentReport{unverifiable, over(confirmed(2, 300))}, nil)
	if len(got.Targets) != 1 || got.Targets[0].Leader.PID != 300 {
		t.Fatalf("targets %+v", got.Targets)
	}
	if len(got.Skipped) != 1 || got.Skipped[0].Reason != SkipRunnerNotOver {
		t.Fatalf("skipped %+v", got.Skipped)
	}
}

func TestALiveRunnerAnywhereSelectsNothing(t *testing.T) {
	got := Select([]SegmentReport{over(confirmed(1, 200)), {Runner: RunnerAlive}}, nil)
	if !got.RunnerAlive || len(got.Targets) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestProtectedGroupsAreNeverTargets(t *testing.T) {
	got := Select([]SegmentReport{over(confirmed(1, 50), confirmed(2, 60), confirmed(3, 200))}, []int{50, 60})
	if len(got.Targets) != 1 || got.Targets[0].Leader.PID != 200 || len(got.Skipped) != 2 || got.Skipped[0].Reason != SkipProtectedGroup {
		t.Fatalf("%+v", got)
	}
}

func TestEntriesOfOneGroupAreOneTarget(t *testing.T) {
	got := Select([]SegmentReport{over(confirmed(1, 200)), over(confirmed(2, 200))}, nil)
	want := []Target{{Leader: Identity{PID: 200, Start: 7}, Entries: []EntryReport{confirmed(1, 200), confirmed(2, 200)}}}
	if !reflect.DeepEqual(got.Targets, want) {
		t.Fatalf("%+v", got.Targets)
	}
}
