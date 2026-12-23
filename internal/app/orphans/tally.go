package orphans

import "slices"

// Tally counts what the start of `serve` has to say about a store (ADR-0083
// decision 4).
type Tally struct {
	Confirmed int
	// Unproven counts leader_gone and unidentified entries.
	Unproven int
	// Incomplete counts runs whose record of this boot is incomplete.
	Incomplete int
}

// HasLiveRunner says whether any recorded runner of a run still exists; its
// processes are then not orphans.
func HasLiveRunner(segments []SegmentReport) bool {
	return slices.ContainsFunc(segments, func(s SegmentReport) bool { return s.Runner == RunnerAlive })
}

// Add counts one run. A run whose runner is alive is skipped.
func (t *Tally) Add(segments []SegmentReport) {
	if HasLiveRunner(segments) {
		return
	}
	for _, segment := range segments {
		for _, entry := range segment.Entries {
			switch entry.State {
			case Confirmed:
				t.Confirmed++
			case LeaderGone, Unidentified:
				t.Unproven++
			}
		}
	}
	if slices.ContainsFunc(segments, func(s SegmentReport) bool { return s.ThisBoot && !s.Complete }) {
		t.Incomplete++
	}
}
