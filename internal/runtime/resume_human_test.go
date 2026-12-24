package runtime_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/resume"
	"agentplane/internal/domain/run"
	"agentplane/internal/runtime"
)

// F3.3 T5: human nodes of a resumed run.

// deciders is a DecisionProvider that notes every request. decide nil approves.
type deciders struct {
	mu     sync.Mutex
	asked  []run.ApprovalRequest
	decide func(context.Context, run.ApprovalRequest) (run.Decision, error)
}

func (d *deciders) Decide(ctx context.Context, request run.ApprovalRequest) (run.Decision, error) {
	d.mu.Lock()
	d.asked = append(d.asked, request)
	d.mu.Unlock()
	if d.decide != nil {
		return d.decide(ctx, request)
	}
	return run.Decision{Approve: true, Comment: "from the provider"}, nil
}

func (d *deciders) nodes() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	ids := []string{}
	for _, request := range d.asked {
		ids = append(ids, request.NodeID)
	}
	slices.Sort(ids)
	return ids
}

func humanNode(prompt string, config graph.NodeConfig) graph.NodeDefinition {
	full := graph.NodeConfig{"prompt": prompt, "context_inputs": []any{"value"}}
	for key, value := range config {
		full[key] = value
	}
	return graph.NodeDefinition{
		Type: "human", Config: full,
		Inputs:  map[string]graph.PortDefinition{"value": {Type: graph.ValueTypeString, Required: true}},
		Outputs: map[string]graph.PortDefinition{"decision": {Type: graph.ValueTypeString, Required: true}},
	}
}

// approvalGraph is a -> ask -> after, a -> other, both ask and other fed by a.
func approvalGraph() *graph.Definition {
	port := graph.PortDefinition{Type: graph.ValueTypeString, Required: true}
	in := map[string]graph.PortDefinition{"value": port}
	out := map[string]graph.PortDefinition{"value": {Type: graph.ValueTypeString}}
	return &graph.Definition{
		ID: "approvals", Inputs: map[string]graph.InputDefinition{},
		Nodes: map[string]graph.NodeDefinition{
			"a": {Type: "shell", Outputs: out}, "ask": humanNode("ship it?", nil),
			"after": {Type: "shell", Inputs: in, Outputs: out}, "other": {Type: "shell", Inputs: in, Outputs: out},
		},
		Edges: []graph.EdgeDefinition{
			{From: "a.outputs.value", To: "ask.inputs.value"}, {From: "a.outputs.value", To: "other.inputs.value"},
			{From: "ask.outputs.decision", To: "after.inputs.value"},
		},
		Outputs: map[string]graph.OutputDefinition{"last": {From: "after.outputs.value"}},
	}
}

// twoApprovals is a -> x and a -> y, two human nodes exposed as graph outputs.
func twoApprovals(config graph.NodeConfig) *graph.Definition {
	d := approvalGraph()
	d.Nodes = map[string]graph.NodeDefinition{"a": d.Nodes["a"], "x": humanNode("x?", config), "y": humanNode("y?", config)}
	d.Edges = []graph.EdgeDefinition{{From: "a.outputs.value", To: "x.inputs.value"}, {From: "a.outputs.value", To: "y.inputs.value"}}
	d.Outputs = map[string]graph.OutputDefinition{"x": {From: "x.outputs.decision"}, "y": {From: "y.outputs.decision"}}
	return d
}

// liveRun is a complete run of definition with every node approved.
func liveRun(t *testing.T, definition *graph.Definition) crashed {
	t.Helper()
	return recordedRun(t, definition, &deciders{})
}

// bothWaiting is a run of twoApprovals cut while both nodes wait: neither is
// answered before both asked.
func bothWaiting(t *testing.T, config graph.NodeConfig) crashed {
	t.Helper()
	var asked sync.WaitGroup
	asked.Add(2)
	provider := &deciders{decide: func(context.Context, run.ApprovalRequest) (run.Decision, error) {
		asked.Done()
		asked.Wait()
		return run.Decision{Approve: true}, nil
	}}
	c := recordedRun(t, twoApprovals(config), provider)
	i := slices.IndexFunc(c.log, func(e events.Event) bool { return e.Type == events.ApprovalDecided })
	c.log = c.log[:i]
	return c
}

func recordedRun(t *testing.T, definition *graph.Definition, provider runtime.DecisionProvider) crashed {
	t.Helper()
	log, values := &failingLog{}, &valueShelf{}
	options := baseOptions(log, values)
	options.Decisions = provider
	if _, err := runtime.Run(context.Background(), definition, nil, &scripted{}, options); err != nil {
		t.Fatal(err)
	}
	return crashed{definition: definition, log: log.accepted, values: values}
}

// until keeps the log up to and including the last node's first event of kind.
func (c crashed) until(t *testing.T, kind events.Type, nodes ...string) crashed {
	t.Helper()
	end := -1
	for _, node := range nodes {
		i := slices.IndexFunc(c.log, func(e events.Event) bool { return e.Type == kind && e.NodeID == node })
		if i < 0 {
			t.Fatalf("no %s for %q in %v", kind, node, summary(c.log))
		}
		end = max(end, i)
	}
	c.log = c.log[:end+1]
	return c
}

// continueWith resumes c with its own provider and returns the new events too.
func (c crashed) continueWith(t *testing.T, selection resume.Selection, provider runtime.DecisionProvider, executor runtime.Executor) (run.Result, *failingLog, error) {
	t.Helper()
	log := &failingLog{}
	options := baseOptions(log, c.values)
	options.Decisions = provider
	r := c.resumption(t, c.facts(), selection)
	r.DecisionComment = "given with the resume"
	result, err := runtime.Resume(context.Background(), c.definition, r, executor, options)
	return result, log, err
}

func ofType(all []events.Event, kind events.Type, node string) []events.Event {
	return slices.DeleteFunc(slices.Clone(all), func(e events.Event) bool { return e.Type != kind || e.NodeID != node })
}

func TestResumeContinuesTheNodeRunOfAWaitingHumanNode(t *testing.T) {
	c := liveRun(t, approvalGraph()).until(t, events.ApprovalRequested, "ask")
	recorded := ofType(c.log, events.ApprovalRequested, "ask")[0]
	provider, executor := &deciders{}, &scripted{}
	result, log, err := c.continueWith(t, resume.Selection{Retry: uncertainNodes(t, c)}, provider, executor)
	if err != nil || result.State != run.RunSucceeded {
		t.Fatalf("%s %v", result.State, err)
	}
	payload := recorded.Payload.(events.ApprovalRequestedPayload)
	want := run.ApprovalRequest{RunID: recorded.RunID, NodeID: "ask", NodeRunID: recorded.NodeRunID, Prompt: payload.Prompt, Context: payload.Context, BlastRadius: payload.BlastRadius}
	if len(provider.asked) != 1 || !reflect.DeepEqual(provider.asked[0], want) || want.BlastRadius == nil || len(want.Context) != 1 {
		t.Errorf("asked %+v, want %+v", provider.asked, want)
	}
	var ask []string
	for _, e := range log.accepted {
		if e.NodeID == "ask" {
			ask = append(ask, string(e.Type))
			if e.NodeRunID != recorded.NodeRunID {
				t.Errorf("%s has node run %s", e.Type, e.NodeRunID)
			}
		}
	}
	if !slices.Equal(ask, []string{"approval_decided", "node_finished"}) || executor.inputs["after"] != "approved" {
		t.Errorf("events %v, after received %q", ask, executor.inputs["after"])
	}
}

// The duration of a waiting node is counted from its recorded start: what it ran
// before the interruption, without the time between the processes.
func TestResumeCountsTheRecordedTimeOfAWaitingNode(t *testing.T) {
	c := liveRun(t, approvalGraph()).until(t, events.ApprovalRequested, "ask")
	c.log = slices.Clone(c.log)
	for i := range c.log {
		c.log[i].Timestamp = time.Unix(1000, 0).UTC()
		if c.log[i].Type == events.ApprovalRequested {
			c.log[i].Timestamp = time.Unix(1000+3600, 0).UTC()
		}
	}
	_, log, err := c.continueWith(t, resume.Selection{Retry: uncertainNodes(t, c)}, &deciders{}, &scripted{})
	if err != nil {
		t.Fatal(err)
	}
	finished := ofType(log.accepted, events.NodeFinished, "ask")[0].Payload.(events.NodeFinishedPayload)
	if d := time.Duration(*finished.DurationMS) * time.Millisecond; d < time.Hour || d > 2*time.Hour {
		t.Errorf("duration %s", d)
	}
}

func TestResumeRejectsAsALiveRunDoes(t *testing.T) {
	for mode, want := range map[string]struct {
		state run.State
		node  run.NodeState
		x     string
	}{"fail": {run.RunFailed, run.NodeFailed, ""}, "continue": {run.RunSucceeded, run.NodeSucceeded, events.ApprovalRejected}} {
		c := bothWaiting(t, graph.NodeConfig{"on_reject": mode})
		result, log, err := c.continueWith(t, resume.Selection{Reject: []string{"x"}, Approve: []string{"y"}}, nil, &scripted{})
		if err != nil || result.State != want.state || nodeByID(t, result, "x").State != want.node || portTexts(result.Outputs)["x"] != want.x {
			t.Errorf("%s: %s %+v %v %v", mode, result.State, result.Outputs, summary(log.accepted), err)
		}
	}
}

// The waiting node is answered only once the pending sibling runs, so the two
// are in one batch.
func TestResumeAsksBesideAPendingBranch(t *testing.T) {
	c := liveRun(t, approvalGraph()).until(t, events.ApprovalRequested, "ask")
	c.log = slices.DeleteFunc(slices.Clone(c.log), func(e events.Event) bool { return e.NodeID == "other" })
	started := make(chan struct{})
	executor := &scripted{hook: func(_ context.Context, id string) error {
		if id == "other" {
			close(started)
		}
		return nil
	}}
	provider := &deciders{decide: func(context.Context, run.ApprovalRequest) (run.Decision, error) {
		select {
		case <-started:
			return run.Decision{Approve: true}, nil
		case <-time.After(10 * time.Second):
			return run.Decision{}, errors.New("the sibling never started")
		}
	}}
	if result, _, err := c.continueWith(t, resume.Selection{}, provider, executor); err != nil || result.State != run.RunSucceeded {
		t.Fatalf("%s %+v %v", result.State, result.Failure, err)
	}
}

// With a limit of one the second waiting node is asked in the next batch.
func TestResumeAsksEveryWaitingNodeWithinTheConcurrencyLimit(t *testing.T) {
	c := bothWaiting(t, nil)
	var mu sync.Mutex
	open, most := 0, 0
	provider := &deciders{decide: func(context.Context, run.ApprovalRequest) (run.Decision, error) {
		mu.Lock()
		open++
		most = max(most, open)
		mu.Unlock()
		defer func() { mu.Lock(); open--; mu.Unlock() }()
		return run.Decision{Approve: true}, nil
	}}
	log := &failingLog{}
	options := baseOptions(log, c.values)
	options.Decisions, options.MaxConcurrency = provider, 1
	result, err := runtime.Resume(context.Background(), c.definition, c.retry(t), &scripted{}, options)
	if err != nil || result.State != run.RunSucceeded || most != 1 || !slices.Equal(provider.nodes(), []string{"x", "y"}) {
		t.Fatalf("%s %v: asked %v, %d at once", result.State, err, provider.nodes(), most)
	}
}

// A run that ends before a waiting node is asked ends that node as cancelled.
func TestResumeCancelsAWaitingNodeThatNoBatchTook(t *testing.T) {
	c := bothWaiting(t, nil)
	log := &failingLog{}
	options := baseOptions(log, c.values)
	options.MaxConcurrency = 1
	r := c.resumption(t, c.facts(), resume.Selection{Reject: []string{"x"}, Approve: []string{"y"}})
	result, err := runtime.Resume(context.Background(), c.definition, r, &scripted{}, options)
	want := []string{"run_resumed", "approval_decided x", "node_finished x failed", "node_finished y cancelled sibling_failed"}
	if err != nil || result.State != run.RunFailed || !slices.Equal(summary(log.accepted)[:4], want) {
		t.Fatalf("%s %v %v", result.State, err, summary(log.accepted))
	}
}

func TestResumeIsCancelledWhileItWaitsAgain(t *testing.T) {
	for _, limit := range []int{1, 2} {
		c := bothWaiting(t, nil)
		ctx, cancel := context.WithCancel(context.Background())
		provider := &deciders{decide: func(ctx context.Context, _ run.ApprovalRequest) (run.Decision, error) {
			cancel()
			<-ctx.Done()
			return run.Decision{}, ctx.Err()
		}}
		log := &failingLog{}
		options := baseOptions(log, c.values)
		options.Decisions, options.MaxConcurrency = provider, limit
		result, err := runtime.Resume(ctx, c.definition, c.retry(t), &scripted{}, options)
		cancel()
		if err != nil || result.State != run.RunCancelled || log.count(events.ApprovalDecided, "x")+log.count(events.ApprovalDecided, "y") != 0 {
			t.Fatalf("limit %d: %s %v %v", limit, result.State, err, summary(log.accepted))
		}
		for _, id := range []string{"x", "y"} {
			if nodeByID(t, result, id).State != run.NodeCancelled {
				t.Errorf("limit %d: %s is %s", limit, id, nodeByID(t, result, id).State)
			}
		}
	}
}

// A second interruption while the node still waits: the next resume finds it
// waiting again, under the same node run.
func TestResumeFindsAWaitingNodeAgainAfterEveryInterruption(t *testing.T) {
	c := liveRun(t, approvalGraph()).until(t, events.ApprovalRequested, "ask")
	nodeRun := recordedNodeRun(c.log, "ask")
	for range 2 {
		ctx, cancel := context.WithCancel(context.Background())
		log := &failingLog{}
		options := baseOptions(log, c.values)
		options.Decisions = &deciders{decide: func(context.Context, run.ApprovalRequest) (run.Decision, error) {
			cancel()
			<-ctx.Done()
			return run.Decision{}, ctx.Err()
		}}
		r := c.retry(t, uncertainNodes(t, c)...)
		if !slices.Equal(r.Plan.Waiting, []string{"ask"}) {
			t.Fatalf("waiting = %v", r.Plan.Waiting)
		}
		if _, err := runtime.Resume(ctx, c.definition, r, &scripted{}, options); err != nil {
			t.Fatal(err)
		}
		cancel()
		// The process dies before it records anything after run_resumed.
		c.log = append(slices.Clone(c.log), log.accepted[0])
	}
	result, _, err := c.continueWith(t, resume.Selection{Approve: []string{"ask"}, Retry: uncertainNodes(t, c)}, nil, &scripted{})
	if err != nil || result.State != run.RunSucceeded || nodeByID(t, result, "ask").NodeRunID != nodeRun {
		t.Fatalf("%s %v", result.State, err)
	}
}

// uncertainNodes lists the nodes of c that need --retry.
func uncertainNodes(t *testing.T, c crashed) []string {
	t.Helper()
	_, err := resume.Build(c.log, c.facts(), resume.Selection{})
	var refusal *resume.Refusal
	if errors.As(err, &refusal) {
		return refusal.Nodes
	}
	if err != nil {
		t.Fatal(err)
	}
	return nil
}

// Decisions given in advance answer a pending and a retried node, the latter
// also after a crash that followed its approval_decided.
func TestResumeAppliesDecisionsGivenInAdvance(t *testing.T) {
	full := liveRun(t, approvalGraph())
	for name, c := range map[string]struct {
		cut   events.Type
		retry []string
	}{
		"pending":                    {cut: events.NodeReady},
		"started, not yet asked":     {cut: events.NodeStarted, retry: []string{"ask"}},
		"decided, not yet finished": {cut: events.ApprovalDecided, retry: []string{"ask"}},
	} {
		cut := full.until(t, c.cut, "ask")
		retry := uncertainNodes(t, cut)
		if c.retry != nil && !slices.Contains(retry, "ask") {
			t.Fatalf("%s: uncertain %v", name, retry)
		}
		provider := &deciders{}
		result, log, err := cut.continueWith(t, resume.Selection{Approve: []string{"ask"}, Retry: retry}, provider, &scripted{})
		if err != nil || result.State != run.RunSucceeded || len(provider.asked) != 0 {
			t.Errorf("%s: %s %v, asked %v", name, result.State, err, provider.nodes())
			continue
		}
		decided := ofType(log.accepted, events.ApprovalDecided, "ask")
		want := events.ApprovalDecidedPayload{Decision: events.ApprovalApproved, Comment: "given with the resume"}
		if len(decided) != 1 || decided[0].Payload != want || log.count(events.ApprovalRequested, "ask") != 1 {
			t.Errorf("%s: %v", name, summary(log.accepted))
		}
	}
}

func TestResumeAsksTheProviderForNodesWithoutAPlannedDecision(t *testing.T) {
	c := bothWaiting(t, nil)
	provider := &deciders{}
	result, log, err := c.continueWith(t, resume.Selection{Reject: []string{"x"}}, provider, &scripted{})
	if err != nil || !slices.Equal(provider.nodes(), []string{"y"}) || result.State != run.RunFailed || log.count(events.ApprovalDecided, "y") != 1 {
		t.Fatalf("%s %v: asked %v, %v", result.State, err, provider.nodes(), summary(log.accepted))
	}
}

// A provider is needed only for a node that this resume asks and that has no
// planned decision; the refusal names each such node and appends nothing.
func TestResumeNeedsAProviderOnlyForUndecidedNodes(t *testing.T) {
	waiting := bothWaiting(t, nil)
	for name, c := range map[string]struct {
		approve []string
		named   []string
	}{"none": {named: []string{"x", "y"}}, "one": {approve: []string{"x"}, named: []string{"y"}}} {
		_, log, err := waiting.continueWith(t, resume.Selection{Approve: c.approve}, nil, &scripted{})
		var preflight *run.PreflightError
		if !errors.As(err, &preflight) || len(log.accepted) != 0 {
			t.Fatalf("%s: %v, appended %v", name, err, summary(log.accepted))
		}
		var named []string
		for _, d := range preflight.Diagnostics.Diagnostics {
			if d.Code != "E_HUMAN_NO_PROVIDER" {
				t.Errorf("%s: %s", name, d.Code)
			}
			named = append(named, d.Location.NodeID)
		}
		if !slices.Equal(named, c.named) {
			t.Errorf("%s: named %v", name, named)
		}
	}
	ended := liveRun(t, approvalGraph()).until(t, events.NodeFinished, "ask")
	if result, _, err := ended.continueWith(t, resume.Selection{Retry: uncertainNodes(t, ended)}, nil, &scripted{}); err != nil || result.State != run.RunSucceeded {
		t.Fatalf("an ended node: %s %v", result.State, err)
	}
}

// A decision for a node that the run never reaches has no effect.
func TestResumeIgnoresADecisionForANodeItNeverReaches(t *testing.T) {
	c := liveRun(t, approvalGraph()).until(t, events.NodeStarted, "a")
	executor := &scripted{hook: func(context.Context, string) error { return errors.New("boom") }}
	result, log, err := c.continueWith(t, resume.Selection{Retry: []string{"a"}, Approve: []string{"ask"}}, nil, executor)
	if err != nil || result.State != run.RunFailed || nodeByID(t, result, "ask").State != run.NodeSkipped || log.count(events.ApprovalRequested, "ask")+log.count(events.ApprovalDecided, "ask") != 0 {
		t.Fatalf("%s %v %v", result.State, err, summary(log.accepted))
	}
}

func TestResumeRefusesADecisionThatNoNodeWouldRead(t *testing.T) {
	c := liveRun(t, approvalGraph()).until(t, events.ApprovalRequested, "ask")
	for name, decisions := range map[string][]resume.Decision{
		"not a human node": {{NodeID: "other"}},
		"unknown":          {{NodeID: "nope"}},
		"twice":            {{NodeID: "ask"}, {NodeID: "ask", Approve: true}},
	} {
		r := c.retry(t, uncertainNodes(t, c)...)
		r.Plan.Decisions = decisions
		log := &failingLog{}
		if _, err := runtime.Resume(context.Background(), c.definition, r, &scripted{}, baseOptions(log, c.values)); err == nil || len(log.accepted) != 0 {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Criterion row 14: a decision given at resume is redacted and bounded as a live
// approval is.
func TestResumeApprovalValidatedLikeLiveApproval(t *testing.T) {
	const secret = "approval-secret-91c4"
	c := bothWaiting(t, nil)
	comment := secret + " " + strings.Repeat("é", events.MaxApprovalComment)
	log := &failingLog{}
	options := baseOptions(log, c.values)
	options.LogRedactions = []string{secret}
	options.Decisions = &deciders{decide: func(context.Context, run.ApprovalRequest) (run.Decision, error) {
		return run.Decision{Approve: true, Comment: comment}, nil
	}}
	r := c.resumption(t, c.facts(), resume.Selection{Approve: []string{"x"}})
	r.DecisionComment = comment
	if _, err := runtime.Resume(context.Background(), c.definition, r, &scripted{}, options); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"x", "y"} {
		decided := ofType(log.accepted, events.ApprovalDecided, id)
		if len(decided) != 1 {
			t.Fatalf("%s: %v", id, summary(log.accepted))
		}
		payload := decided[0].Payload.(events.ApprovalDecidedPayload)
		if strings.Contains(payload.Comment, secret) || payload.Validate() != nil || decided[0].NodeRunID != recordedNodeRun(c.log, id) {
			t.Errorf("%s: %d bytes %v", id, len(payload.Comment), payload.Validate())
		}
	}
}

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
