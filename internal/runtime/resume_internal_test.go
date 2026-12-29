package runtime

import (
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// The attempt diff budget is per run: a resume starts with what is left of it.
func TestChargeRecordedTakesStoredPatchesFromTheDiffBudget(t *testing.T) {
	m := &runMachine{diffs: &diffRecorder{budget: 10}}
	m.chargeRecorded([]events.Event{
		{Payload: events.AttemptDiffPayload{Path: "a", Patch: "1234"}},
		{Payload: events.AttemptDiffPayload{PatchBytes: 4}}, // the summary repeats no patch
		{Payload: events.AttemptDiffPayload{Path: "b", Patch: "12"}},
	})
	if m.diffs.budget != 4 {
		t.Fatalf("budget = %d, want 4", m.diffs.budget)
	}
}
