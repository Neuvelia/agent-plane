package runtime_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// A cancelled node with no failed node and no run cancel stops the resume.
func TestResumeRefusesASettledNodeWithoutARecordedCause(t *testing.T) {
	definition := resumeGraph()
	s := newSynthetic(t, definition)
	s.add("c", events.NodeStarted, events.NodeStartedPayload{})
	s.add("c", events.NodeFinished, events.NodeFinishedPayload{Status: "cancelled"})
	values := &valueShelf{}
	if _, err := values.KeepValue(jobInput()["job"]); err != nil {
		t.Fatal(err)
	}
	c := crashed{definition: definition, inputs: jobInput(), log: s.log, values: values}
	appended, executor := &failingLog{}, &scripted{}
	_, err := runtime.Resume(context.Background(), definition, c.retry(t), executor, baseOptions(appended, values))
	if err == nil || !strings.Contains(err.Error(), "without a recorded cause") || len(appended.accepted) != 0 || len(executor.calls) != 0 {
		t.Fatalf("%v, appended %v, ran %v", err, summary(appended.accepted), executor.calls)
	}
}

func TestResumeRefusesWithoutAGraphInputThatIsStillRead(t *testing.T) {
	c := interrupt(t, resumeGraph(), jobInput(), &scripted{}, events.NodeStarted, "a")
	r := c.retry(t, "a")
	r.Inputs = nil
	appended, executor := &failingLog{}, &scripted{}
	_, err := runtime.Resume(context.Background(), c.definition, r, executor, baseOptions(appended, c.values))
	if err == nil || len(appended.accepted) != 0 || len(executor.calls) != 0 {
		t.Fatalf("%v, appended %v, ran %v", err, summary(appended.accepted), executor.calls)
	}
}

func TestFinishingResumeCountsNodeDurationFromNodeStarted(t *testing.T) {
	// u recorded its start and, one second later, its attempt.
	_, appended := finishResume(t, finishGraph(), failNode(inFlight(t), "executor", "").log, nil)
	i := slices.IndexFunc(appended.accepted, func(e events.Event) bool { return e.Type == events.NodeFinished && e.NodeID == "u" })
	if i < 0 {
		t.Fatalf("events = %v", summary(appended.accepted))
	}
	duration := appended.accepted[i].Payload.(events.NodeFinishedPayload).DurationMS
	if duration == nil || *duration < 1000 || *duration >= 60_000 {
		t.Fatalf("duration = %v, want the recorded second", duration)
	}
}

func TestFinishingResumeDoesNotEndAnAttemptTwice(t *testing.T) {
	s := failNode(inFlight(t), "executor", "")
	s.add("u", events.AttemptFinished, events.AttemptFinishedPayload{Outcome: "execution_error"})
	result, appended := finishResume(t, finishGraph(), s.log, nil)
	if result.State != run.RunFailed || slices.ContainsFunc(appended.accepted, func(e events.Event) bool { return e.Type == events.AttemptFinished }) {
		t.Fatalf("%s %v", result.State, summary(appended.accepted))
	}
}

// Each graph is refused by the preflight of a run. A resume that only finishes
// the run has none, so it closes the run and evaluates no policy (F3.3 open
// point 4, decided 2026-12-31).
func TestFinishingResumeRunsNoPreflight(t *testing.T) {
	for name, test := range map[string]struct {
		code     string
		executor runtime.Executor
		edit     func(*graph.Definition, *graph.NodeDefinition)
	}{
		"policy": {"policy_unenforceable", &scripted{}, func(d *graph.Definition, p *graph.NodeDefinition) {
			d.Policy = graph.PolicyConfig{"mode": "enforce"}
			p.Config = graph.NodeConfig{"policy": map[string]any{"network": "off"}}
		}},
		"secret": {"secret_provider_unavailable", &recordingExecutor{}, func(d *graph.Definition, p *graph.NodeDefinition) {
			d.Secrets = map[string]graph.SecretDefinition{"token": {SecretRef: "env/AP_GONE"}}
			p.Config = graph.NodeConfig{"secret_env": map[string]any{"TOKEN": "token"}}
		}},
		"loop": {"E_LOOP_PREFLIGHT", &scripted{}, func(_ *graph.Definition, p *graph.NodeDefinition) {
			*p = isolatedShell(".", "true", 2)
			delete(p.Config, "isolation")
		}},
		"human": {"E_HUMAN_NO_PROVIDER", &scripted{}, func(*graph.Definition, *graph.NodeDefinition) {}},
	} {
		t.Run(name, func(t *testing.T) {
			definition := finishGraph()
			pending := definition.Nodes["p"]
			test.edit(definition, &pending)
			definition.Nodes["p"] = pending
			_, err := runtime.Run(context.Background(), definition, nil, test.executor, baseOptions(&failingLog{}, &valueShelf{}))
			var refused *run.PreflightError
			if !errors.As(err, &refused) || refused.Diagnostics.Diagnostics[0].Code != test.code {
				t.Fatalf("a run of this graph: %v, want %s", err, test.code)
			}

			s := newSynthetic(t, definition).succeed("k").succeed("e")
			result, appended := finishResume(t, definition, cancelRecorded(s).log, nil)
			if result.State != run.RunCancelled || appended.count(events.PolicyEvaluated, "") != 0 {
				t.Fatalf("%s %v", result.State, summary(appended.accepted))
			}
		})
	}
}

// A live run records its graph inputs right after run_started. A log that ended
// before them gets them from the resume, once.
func TestResumeRecordsTheGraphInputsTheLogEndedBefore(t *testing.T) {
	log, values := &failingLog{}, &valueShelf{}
	options := baseOptions(log, values)
	options.RecordValues = true
	if _, err := runtime.Run(context.Background(), resumeGraph(), jobInput(), &scripted{}, options); err != nil {
		t.Fatal(err)
	}
	if _, err := values.KeepValue(jobInput()["job"]); err != nil {
		t.Fatal(err)
	}
	for kept, want := range map[int][]string{1: {"inputs.job"}, 2: nil} {
		c := crashed{definition: resumeGraph(), inputs: jobInput(), log: log.accepted[:kept], values: values}
		appended := &failingLog{}
		options := baseOptions(appended, values)
		options.RecordValues = true
		if _, err := runtime.Resume(context.Background(), c.definition, c.retry(t), &scripted{}, options); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, e := range appended.accepted {
			if p, ok := e.Payload.(events.ValueRecordedPayload); ok && e.NodeID == "" {
				got = append(got, p.Port)
			}
		}
		if !slices.Equal(got, want) || appended.accepted[0].Type != events.RunResumed {
			t.Errorf("log of %d events: recorded %v, want %v; first %s", kept, got, want, appended.accepted[0].Type)
		}
		if want != nil && appended.accepted[1].Type != events.ValueRecorded {
			t.Errorf("the graph input does not follow run_resumed: %v", summary(appended.accepted))
		}
	}
}
