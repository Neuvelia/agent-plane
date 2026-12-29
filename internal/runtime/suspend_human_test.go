package runtime_test

import (
	"context"
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// oneApproval is a -> ask.
func oneApproval() *graph.Definition {
	d := approvalGraph()
	d.Nodes = map[string]graph.NodeDefinition{"a": d.Nodes["a"], "ask": d.Nodes["ask"]}
	d.Edges, d.Outputs = d.Edges[:1], map[string]graph.OutputDefinition{}
	return d
}

// A waiting approval stays undecided: a resume may answer it.
//
// roadmap: F3.3-AC2, F3.4-AC2
func TestHangupLeavesAnApprovalUndecided(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	s := runSuspended(t, ctx, oneApproval(), &scripted{}, func(o *runtime.Options) {
		o.Decisions = &deciders{decide: func(ctx context.Context, _ run.ApprovalRequest) (run.Decision, error) {
			hangUp()
			<-ctx.Done()
			return run.Decision{}, ctx.Err()
		}}
	})
	s.assertSuspended(t)
	c := s.crashed(oneApproval())
	plan, err := resume.Build(c.log, c.facts(), resume.Selection{Approve: []string{"ask"}})
	if err != nil || !slices.Equal(plan.Waiting, []string{"ask"}) {
		t.Fatalf("waiting %v, %v", plan.Waiting, err)
	}
}

// A decision given at the moment of the hangup is recorded, but nothing accepted
// it: the node is uncertain.
//
// roadmap: F3.4-AC2
func TestDecisionAtTheHangupIsRecordedWithoutANodeEnd(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	s := runSuspended(t, ctx, oneApproval(), &scripted{}, func(o *runtime.Options) {
		o.Decisions = &deciders{decide: func(context.Context, run.ApprovalRequest) (run.Decision, error) {
			hangUp()
			return run.Decision{Approve: true}, nil
		}}
	})
	if s.result.State != run.RunInterrupted || s.log.count(events.ApprovalDecided, "ask") != 1 || s.log.count(events.NodeFinished, "ask") != 0 {
		t.Fatalf("run %s: %v", s.result.State, kinds(s.log.accepted))
	}
	if got := s.uncertain(t, oneApproval()); !slices.Equal(got, []string{"ask"}) {
		t.Fatalf("uncertain %v", got)
	}
}
