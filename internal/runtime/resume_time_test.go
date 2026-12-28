package runtime_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// ranFor moves the last event of the log, so the planner sees that time spent.
func (c crashed) ranFor(d time.Duration) crashed {
	c.log = slices.Clone(c.log)
	c.log[len(c.log)-1].Timestamp = c.log[0].Timestamp.Add(d)
	return c
}

// The deadline is what is left of the limit. The node ends by itself only after
// ten seconds, so arming the full hour would let the run succeed.
func TestResumeArmsTheRemainingTimeNotTheFullLimit(t *testing.T) {
	c := interruptedAtB(t).ranFor(time.Hour - 20*time.Millisecond)
	facts, limit := c.facts(), time.Hour
	facts.RunLimit = &limit
	r := c.resumption(t, facts, resume.Selection{Retry: []string{"b"}})
	if r.Plan.Remaining == nil || *r.Plan.Remaining != 20*time.Millisecond {
		t.Fatalf("remaining = %v", r.Plan.Remaining)
	}
	executor := &scripted{hook: func(ctx context.Context, _ string) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Second):
			return nil
		}
	}}
	options := baseOptions(&failingLog{}, c.values)
	options.TimeLimits.RunTimeoutCap = time.Hour
	result, err := runtime.Resume(context.Background(), c.definition, r, executor, options)
	if err != nil || result.State != run.RunCancelled || result.Reason != run.CancelRunTimeout {
		t.Fatalf("%s %s %v", result.State, result.Reason, err)
	}
	finished := result.Events[len(result.Events)-1].Payload.(events.RunFinishedPayload)
	if spent := time.Duration(finished.DurationMS) * time.Millisecond; spent < time.Hour-time.Minute { // a minute for a wall clock that steps back
		t.Errorf("duration = %s, want the time of both processes", spent)
	}
}

func TestResumeRefusesAPlanWithoutTheRunLimit(t *testing.T) {
	c := interruptedAtB(t)
	log := &failingLog{}
	options := baseOptions(log, c.values)
	options.TimeLimits.RunTimeoutCap = time.Hour
	long := 2 * time.Hour
	for _, remaining := range []*time.Duration{nil, &long} {
		r := c.retry(t, "b")
		r.Plan.Remaining = remaining
		if _, err := runtime.Resume(context.Background(), c.definition, r, &scripted{}, options); err == nil {
			t.Errorf("remaining %v was accepted", remaining)
		}
	}
	if len(log.accepted) != 0 {
		t.Errorf("appended %v", summary(log.accepted))
	}
}

func TestResumeAppliesNodeTimeouts(t *testing.T) {
	definition := resumeGraph()
	one := 1
	node := definition.Nodes["b"]
	node.TimeoutSeconds = &one
	definition.Nodes["b"] = node
	c := interrupt(t, definition, jobInput(), &scripted{}, events.NodeStarted, "b")
	executor := &scripted{hook: func(ctx context.Context, id string) error {
		if id != "b" {
			return nil
		}
		<-ctx.Done()
		return ctx.Err()
	}}
	options := baseOptions(&failingLog{}, c.values)
	options.TimeLimits.SecondUnit = time.Millisecond
	result, err := runtime.Resume(context.Background(), c.definition, c.retry(t, "b"), executor, options)
	if err != nil || result.State != run.RunFailed || result.Failure.Kind != run.FailureTimeout || result.Reason != run.CancelNodeTimeout {
		t.Fatalf("%s %+v %v", result.State, result.Failure, err)
	}
}
