package runtime_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// Cut after every event, decide every node that still takes a decision: the run
// ends as the uninterrupted one did.
func TestResumeAfterEveryEventEndsAsTheUninterruptedRun(t *testing.T) {
	d := approvalGraph()
	d.Nodes["second"] = humanNode("and this?", nil)
	d.Edges = append(d.Edges, graph.EdgeDefinition{From: "other.outputs.value", To: "second.inputs.value"})
	d.Outputs["second"] = graph.OutputDefinition{From: "second.outputs.decision"}
	full := liveRun(t, d)
	want := terminalStates(full.log)
	for i := 1; i < len(full.log); i++ {
		c := full
		c.log = full.log[:i]
		if len(uncertainNodes(t, c)) == 0 && finishes(t, c) {
			continue // only run_finished is missing and nothing is asked
		}
		retry := uncertainNodes(t, c)
		var approve []string
		for _, id := range []string{"ask", "second"} {
			state := terminalStates(c.log)[id]
			asked := slices.Contains(retry, id) || !slices.ContainsFunc(c.log, func(e events.Event) bool { return e.Type == events.NodeStarted && e.NodeID == id })
			waiting := len(ofType(c.log, events.ApprovalRequested, id)) > 0 && len(ofType(c.log, events.ApprovalDecided, id)) == 0
			if state == "" && (asked || waiting) {
				approve = append(approve, id)
			}
		}
		result, log, err := c.continueWith(t, resume.Selection{Retry: retry, Approve: approve}, nil, &scripted{})
		if err != nil {
			t.Fatalf("cut after %s: %v", summary(c.log), err)
		}
		if got := terminalStates(append(slices.Clone(c.log), log.accepted...)); !reflect.DeepEqual(got, want) || result.State != run.RunSucceeded {
			t.Fatalf("cut %d: %v, want %v", i, got, want)
		}
		if got := portTexts(result.Outputs); got["last"] != "after(approved)" || got["second"] != "approved" {
			t.Fatalf("cut %d: outputs %v", i, got)
		}
	}
}

func finishes(t *testing.T, c crashed) bool {
	t.Helper()
	plan, err := resume.Build(c.log, c.facts(), resume.Selection{})
	return err == nil && len(plan.Pending)+len(plan.Waiting) == 0
}

// terminalStates maps every ended node to its recorded status.
func terminalStates(all []events.Event) map[string]string {
	states := map[string]string{}
	for _, e := range all {
		switch p := e.Payload.(type) {
		case events.NodeFinishedPayload:
			states[e.NodeID] = p.Status
		case events.NodeTerminatedPayload:
			states[e.NodeID] = p.Status
		}
	}
	return states
}
