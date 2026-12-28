package runtime

import (
	"context"
	"testing"
	"time"

	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/run"
)

// keptNothing accepts every value.
type keptNothing struct{}

func (keptNothing) KeepValue(graph.Value) (string, error) { return "", nil }

// The scheduler itself ends live delivery: here nobody reads and the context
// never signals the pump, which would otherwise still be sending when the caller
// closes the channel, and panic.
//
// roadmap: F3.4-AC2
func TestSuspendedRunLeavesNoSenderOnTheLiveChannel(t *testing.T) {
	parent, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	exec := executorFunc(func(context.Context, string, graph.NodeDefinition, map[string]graph.Value) (map[string]graph.Value, error) {
		cancel(run.CancelCause{Reason: run.CancelInterrupt, Hangup: true})
		return nil, nil
	})
	live := make(chan events.Event)
	options := timeoutOptions(time.Second)
	options.Persist, options.AcceptedValues, options.LiveEvents = func(events.Event) error { return nil }, keptNothing{}, live
	result, err := Run(unsignalledContext{parent}, definition(map[string]graph.NodeDefinition{"a": {Type: "shell"}}), nil, exec, options)
	if err != nil || result.State != run.RunInterrupted {
		t.Fatalf("%v %s", err, result.State)
	}
	select {
	case e := <-live:
		t.Fatalf("%s is still being sent", e.Type)
	case <-time.After(20 * time.Millisecond): // a wrong sender is already waiting; a slow machine can only miss it
	}
	close(live)
}
