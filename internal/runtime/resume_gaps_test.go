package runtime_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/run"
	"agentplane/internal/runtime"
)

// Facts of the node run that --retry abandons are not inherited. This pins the
// known limit of F3.3-Q14; its answer may change the expected level.
func TestResumeReadsNoFactsOfAnAbandonedNodeRun(t *testing.T) {
	definition := radiusGraph()
	evidence := &events.NodeEvidencePayload{AdapterID: "fake", AdapterVersion: "1", ChangedFiles: []events.ChangedFile{{Path: "main.go", Provenance: "observed"}}}
	executor := func(evidence *events.NodeEvidencePayload) composition {
		return composition{hook: func(context.Context, string, graph.NodeDefinition, map[string]graph.Value, runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
			return map[string]graph.Value{"value": graph.NewStringValue("done")}, evidence, nil
		}}
	}
	levels := func(with *events.NodeEvidencePayload) (*events.BlastRadius, []events.Event, *valueShelf) {
		log, values := &failingLog{}, &valueShelf{}
		options := baseOptions(log, values)
		options.Decisions = approveAll{}
		if _, err := runtime.Run(context.Background(), definition, nil, executor(with), options); err != nil {
			t.Fatal(err)
		}
		return approvalRadius(t, log.accepted), log.accepted, values
	}
	bare, _, _ := levels(nil)
	abandoned, log, values := levels(evidence)
	i := slices.IndexFunc(log, func(e events.Event) bool { return e.Type == events.NodeEvidence })
	c := crashed{definition: definition, log: log[:i+1], values: values}
	resumed := &failingLog{}
	options := baseOptions(resumed, values)
	options.Decisions = approveAll{}
	if _, err := runtime.Resume(context.Background(), definition, c.retry(t, "work"), executor(nil), options); err != nil {
		t.Fatal(err)
	}
	if got := approvalRadius(t, resumed.accepted); got.Level != bare.Level || got.Level == abandoned.Level {
		t.Fatalf("level after the retry = %s, without evidence %s, with the abandoned evidence %s", got.Level, bare.Level, abandoned.Level)
	}
}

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
