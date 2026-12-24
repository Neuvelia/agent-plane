package runtime_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/resume"
	"agentplane/internal/domain/run"
	"agentplane/internal/runtime"
)

func TestResumeOfIsolatedNodesIsRefused(t *testing.T) {
	isolated := shellUnits(map[string]graph.NodeDefinition{"b": isolatedShell(t.TempDir(), "true", 1)})
	for name, log := range map[string][]events.Event{
		"starting": newSynthetic(t, isolated).log,
		"finishes": cancelRecorded(newSynthetic(t, isolated)).log,
	} {
		c := crashed{definition: isolated, values: &valueShelf{}, log: log}
		facts := crashed{definition: isolated, values: c.values, log: newSynthetic(t, isolated).log}.facts()
		appended := &failingLog{}
		_, err := runtime.Resume(context.Background(), isolated, c.resumption(t, facts, resume.Selection{}), &scripted{}, baseOptions(appended, c.values))
		var unsupported *runtime.ResumeUnsupportedError
		if !errors.As(err, &unsupported) || unsupported.Limit != runtime.ResumeIsolated || !slices.Equal(unsupported.Nodes, []string{"b"}) || len(appended.accepted) != 0 {
			t.Errorf("%s: %v, appended %d", name, err, len(appended.accepted))
		}
	}
}

func TestResumeRefusesPartsThatDoNotBelongTogether(t *testing.T) {
	c := interruptedAtB(t)
	other := interruptedAtB(t)
	cases := map[string]func(r *runtime.Resumption, o *runtime.Options, d *graph.Definition){
		"no persist":         func(_ *runtime.Resumption, o *runtime.Options, _ *graph.Definition) { o.Persist = nil },
		"no accepted values": func(_ *runtime.Resumption, o *runtime.Options, _ *graph.Definition) { o.AcceptedValues = nil },
		"another graph": func(_ *runtime.Resumption, _ *runtime.Options, d *graph.Definition) {
			d.Nodes["e"] = graph.NodeDefinition{Type: "shell"}
		},
		"another command": func(_ *runtime.Resumption, _ *runtime.Options, d *graph.Definition) {
			n := d.Nodes["d"]
			n.Config = graph.NodeConfig{"command": "other"}
			d.Nodes["d"] = n
		},
		"events of two runs": func(r *runtime.Resumption, _ *runtime.Options, _ *graph.Definition) {
			r.Log = append(slices.Clone(r.Log), other.log[len(other.log)-1])
		},
		"an empty log": func(r *runtime.Resumption, _ *runtime.Options, _ *graph.Definition) { r.Log = nil },
		"a stale plan": func(r *runtime.Resumption, _ *runtime.Options, _ *graph.Definition) {
			r.Log = c.log[:len(c.log)-1]
		},
		"a kept node planned as pending": func(r *runtime.Resumption, _ *runtime.Options, _ *graph.Definition) {
			r.Plan.Kept, r.Plan.Pending = []string{"c"}, []string{"a", "d"}
		},
		"an uncertain node not retried": func(r *runtime.Resumption, _ *runtime.Options, _ *graph.Definition) { r.Plan.Retried = []string{} },
		"no value for a kept node":      func(r *runtime.Resumption, _ *runtime.Options, _ *graph.Definition) { delete(r.Outputs, "a") },
		"no value for a graph output":   func(r *runtime.Resumption, _ *runtime.Options, _ *graph.Definition) { delete(r.Outputs, "c") },
		"a value of another type": func(r *runtime.Resumption, _ *runtime.Options, _ *graph.Definition) {
			r.Outputs["a"]["value"] = graph.NewBooleanValue(true)
		},
		"a value of a pending node": func(r *runtime.Resumption, _ *runtime.Options, _ *graph.Definition) {
			r.Outputs["d"] = map[string]graph.Value{"value": graph.NewStringValue("x")}
		},
		"an undeclared input": func(r *runtime.Resumption, _ *runtime.Options, _ *graph.Definition) {
			r.Inputs = map[string]graph.Value{"other": graph.NewStringValue("x")}
		},
	}
	for name, change := range cases {
		definition, log := resumeGraph(), &failingLog{}
		r, options := c.retry(t, "b"), baseOptions(log, c.values)
		change(&r, &options, definition)
		executor := &scripted{}
		result, err := runtime.Resume(context.Background(), definition, r, executor, options)
		if err == nil || result.RunID != "" || len(log.accepted) != 0 || len(executor.calls) != 0 {
			t.Errorf("%s: %v, appended %v, calls %v", name, err, summary(log.accepted), executor.calls)
		}
	}
}

// job is read only by the kept node a, so the resume does not need it again.
func TestResumeNeedsNoInputThatOnlyKeptNodesRead(t *testing.T) {
	c := interruptedAtB(t)
	r := c.retry(t, "b")
	r.Inputs = nil
	if result := c.resume(t, r, &scripted{}, &failingLog{}); result.State != run.RunSucceeded {
		t.Fatalf("%s %+v", result.State, result.Failure)
	}
}

func TestResumePreflightFailureAppendsNothing(t *testing.T) {
	c := interruptedAtB(t)
	log := &failingLog{}
	options := baseOptions(log, c.values)
	options.MaxConcurrency = -1
	if _, err := runtime.Resume(context.Background(), c.definition, c.retry(t, "b"), &scripted{}, options); err == nil || len(log.accepted) != 0 {
		t.Fatalf("%v, appended %v", err, summary(log.accepted))
	}
}
