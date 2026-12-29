package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// heldNode hands its context to the test, then (when hold is set) waits for
// cancellation and for release, so a run stays live as long as a test needs.
type heldNode struct {
	hold    bool
	started chan context.Context
	release chan struct{}
}

func (h *heldNode) ExecuteNode(ctx context.Context, _ string, _ graph.NodeDefinition, _ map[string]graph.Value) (map[string]graph.Value, error) {
	h.started <- ctx
	if !h.hold {
		return nil, nil
	}
	<-ctx.Done()
	<-h.release
	return nil, ctx.Err()
}

// cancelFixture serves runs of one Shell node through the real runtime, with a
// store writer before the hub as `serve` composes it: a store failure stops the
// run without a typed cause and is reported as a StorageError.
type cancelFixture struct {
	s         *Server
	ts        *httptest.Server
	node      *heldNode
	parent    context.Context
	interrupt context.CancelCauseFunc
	// failCancel makes the store refuse cancel_requested before writing it.
	failCancel bool
	// detached starts the run without its cancel handle.
	detached bool
	// values makes the run resumable.
	values runtime.AcceptedValues
}

func newCancelFixture(t *testing.T, hold bool) *cancelFixture {
	t.Helper()
	f := &cancelFixture{node: &heldNode{hold: hold, started: make(chan context.Context, 1), release: make(chan struct{})}}
	f.parent, f.interrupt = context.WithCancelCause(context.Background())
	t.Cleanup(func() { f.interrupt(nil) })
	f.s, f.ts = newServer(t, f.start)
	return f
}

func (f *cancelFixture) start(ctx context.Context, request StartRequest, persist func(events.Event) error, _ runtime.DecisionProvider) error {
	if err := BeginRun(ctx); err != nil {
		return err
	}
	writer := f.s.Store.NewWriter([]byte("schema_version: 0\n"))
	runCtx, stop := context.WithCancel(f.parent)
	defer stop()
	sink := func(e events.Event) error {
		if f.failCancel && e.Type == events.CancelRequested {
			stop()
			return errors.New("sync event log: injected failure")
		}
		if err := writer.Append(e); err != nil {
			stop()
			return err
		}
		return persist(e)
	}
	opts := runtime.Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}, Persist: sink, CancelHandle: request.Cancel, AcceptedValues: f.values, TimeLimits: runtime.TimeLimits{AbandonBound: time.Minute}}
	if f.detached {
		opts.CancelHandle = nil
	}
	def := &graph.Definition{SchemaVersion: graph.SchemaVersionV0, ID: "cancel", Inputs: map[string]graph.InputDefinition{}, Nodes: map[string]graph.NodeDefinition{"a": {Type: "shell"}}, Edges: []graph.EdgeDefinition{}, Outputs: map[string]graph.OutputDefinition{}}
	result, err := runtime.Run(runCtx, def, nil, f.node, opts)
	if closeErr := writer.Close(); closeErr != nil && result.PersistError == nil {
		result.PersistError = closeErr
	}
	if err != nil {
		return err
	}
	if result.PersistError != nil {
		return &StorageError{Err: result.PersistError}
	}
	return nil
}

// startRun starts a run and waits until its node runs; it returns the run ID
// and the node's context.
func (f *cancelFixture) startRun(t *testing.T) (string, context.Context) {
	t.Helper()
	resp, body := do(t, f.ts, "POST", "/runs", `{"graph_path":"/x"}`, true)
	var started struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal([]byte(body), &started); err != nil || resp.StatusCode != http.StatusAccepted {
		t.Fatalf("start: %d %s", resp.StatusCode, body)
	}
	return started.RunID, <-f.node.started
}

// awaitEnd waits until the hub holds the run's end.
func (f *cancelFixture) awaitEnd(t *testing.T, id string) {
	t.Helper()
	live, ok := f.s.Hub.Live(id)
	if !ok {
		t.Fatalf("run %s is not live", id)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for {
		_, done, changed := live.From(0)
		if done {
			return
		}
		select {
		case <-changed:
		case <-ctx.Done():
			t.Fatal("the run did not end")
		}
	}
}

type cancelAnswer struct {
	Status int
	Error  struct{ Code string }
	Cancel *cancelAccepted
	Run    *finishedRun
}

func postCancel(t *testing.T, ts *httptest.Server, id string) cancelAnswer {
	t.Helper()
	resp, body := do(t, ts, "POST", "/runs/"+id+"/cancel", "", true)
	answer := cancelAnswer{Status: resp.StatusCode}
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		t.Fatalf("%d %q: %v", resp.StatusCode, body, err)
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("content type %q", resp.Header.Get("Content-Type"))
	}
	return answer
}

func storedCancelFacts(t *testing.T, s *Server, id string) []events.CancelRequestedPayload {
	t.Helper()
	rec, err := s.Store.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	var facts []events.CancelRequestedPayload
	for _, e := range rec.Events {
		if p, ok := e.Payload.(events.CancelRequestedPayload); ok {
			facts = append(facts, p)
		}
	}
	return facts
}

var apiUserCancel = events.CancelRequestedPayload{Scope: events.CancelScopeRun, Reason: events.ReasonUserCancel, Source: events.CancelSourceAPI}

// 202: the cancel_requested fact is in the store when the answer arrives, the
// node is cancelled only after it, and the run ends cancelled/user_cancel.
//
// roadmap: F3.4-AC2
func TestCancelRouteAnswers202OnceTheFactIsStored(t *testing.T) {
	f := newCancelFixture(t, true)
	id, nodeCtx := f.startRun(t)
	answer := postCancel(t, f.ts, id)
	if answer.Status != http.StatusAccepted || answer.Cancel == nil || *answer.Cancel != (cancelAccepted{RunID: id, Reason: events.ReasonUserCancel}) {
		t.Fatalf("answer %+v", answer)
	}
	if facts := storedCancelFacts(t, f.s, id); len(facts) != 1 || facts[0] != apiUserCancel {
		t.Fatalf("stored cancel facts at 202: %+v", facts)
	}
	<-nodeCtx.Done()
	close(f.node.release)
	f.awaitEnd(t, id)
	rec, err := f.s.Store.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	if finished, ok := runFinishedOf(rec.Events); !ok || finished.Status != string(run.RunCancelled) || finished.Reason != events.ReasonUserCancel {
		t.Fatalf("run_finished %+v", finished)
	}
}

// 202 already_requested: a repeat writes nothing; once the run has finished
// every repeat is the same 409 run_finished with the recorded outcome.
//
// roadmap: F3.4-AC2
func TestCancelRouteIsIdempotent(t *testing.T) {
	f := newCancelFixture(t, true)
	id, _ := f.startRun(t)
	if first := postCancel(t, f.ts, id); first.Status != http.StatusAccepted {
		t.Fatalf("first %+v", first)
	}
	repeat := postCancel(t, f.ts, id)
	if repeat.Status != http.StatusAccepted || repeat.Cancel == nil || *repeat.Cancel != (cancelAccepted{RunID: id, Reason: events.ReasonUserCancel, AlreadyRequested: true}) {
		t.Fatalf("repeat %+v", repeat)
	}
	close(f.node.release)
	f.awaitEnd(t, id)
	for range 2 {
		after := postCancel(t, f.ts, id)
		if after.Status != http.StatusConflict || after.Error.Code != codeRunFinished || after.Run == nil || *after.Run != (finishedRun{ID: id, Status: string(run.RunCancelled), Reason: events.ReasonUserCancel}) {
			t.Fatalf("after the end %+v", after)
		}
	}
	if facts := storedCancelFacts(t, f.s, id); len(facts) != 1 {
		t.Fatalf("want exactly one stored cancel_requested, got %+v", facts)
	}
}

// 202 already_requested with the other cause's reason when that cause came first.
//
// roadmap: F3.4-AC2
func TestCancelRouteAfterAnInterruptReportsTheInterrupt(t *testing.T) {
	f := newCancelFixture(t, true)
	id, nodeCtx := f.startRun(t)
	f.interrupt(run.CancelCause{Reason: run.CancelInterrupt})
	<-nodeCtx.Done()
	answer := postCancel(t, f.ts, id)
	if answer.Status != http.StatusAccepted || answer.Cancel == nil || *answer.Cancel != (cancelAccepted{RunID: id, Reason: events.ReasonInterrupt, AlreadyRequested: true}) {
		t.Fatalf("answer %+v", answer)
	}
	close(f.node.release)
	f.awaitEnd(t, id)
	if facts := storedCancelFacts(t, f.s, id); len(facts) != 1 || facts[0].Reason != events.ReasonInterrupt {
		t.Fatalf("stored cancel facts %+v", facts)
	}
}

// 409 run_finished for a run that ended on its own, live or from the store: the
// recorded status says the cancel changed nothing.
//
// roadmap: F3.4-AC2
func TestCancelRouteOfAFinishedRunIs409WithTheRecordedOutcome(t *testing.T) {
	f := newCancelFixture(t, false)
	id, _ := f.startRun(t)
	f.awaitEnd(t, id)
	answer := postCancel(t, f.ts, id)
	if answer.Status != http.StatusConflict || answer.Error.Code != codeRunFinished || answer.Run == nil || *answer.Run != (finishedRun{ID: id, Status: string(run.RunSucceeded)}) {
		t.Fatalf("live %+v", answer)
	}
	if facts := storedCancelFacts(t, f.s, id); len(facts) != 0 {
		t.Fatalf("a finished run gained %+v", facts)
	}
	other := newCancelFixture(t, false) // a new server: the run is only in the store
	writeStoredRun(t, other.s.Store, []events.Event{fakeEvent(1, events.RunStarted, events.RunStartedPayload{NodeCount: 1}), fakeEvent(2, events.RunFinished, events.RunFinishedPayload{Status: "failed", FailureKind: "node"})})
	stored := postCancel(t, other.ts, runID)
	if stored.Status != http.StatusConflict || stored.Error.Code != codeRunFinished || stored.Run == nil || *stored.Run != (finishedRun{ID: runID, Status: "failed"}) {
		t.Fatalf("stored %+v", stored)
	}
}

// 409 run_not_active for a stored run this server does not execute: an
// interrupted run, one another process is writing, or a run without a handle.
//
// roadmap: F3.4-AC2
func TestCancelRouteOfARunThisServerDoesNotExecuteIs409NotActive(t *testing.T) {
	s, ts := newServer(t, nil)
	writeStoredRun(t, s.Store, []events.Event{fakeEvent(1, events.RunStarted, events.RunStartedPayload{NodeCount: 1})})
	if answer := postCancel(t, ts, runID); answer.Status != http.StatusConflict || answer.Error.Code != codeRunNotActive {
		t.Fatalf("interrupted %+v", answer)
	}
	var doc struct{ Run inactiveRun }
	_, body := do(t, ts, "POST", "/runs/"+runID+"/cancel", "", true)
	if err := json.Unmarshal([]byte(body), &doc); err != nil || doc.Run != (inactiveRun{ID: runID, Status: "interrupted"}) {
		t.Fatalf("body %s", body)
	}

	other := "55555555-5555-4555-8555-555555555555"
	w := s.Store.NewWriter([]byte("schema_version: 0\n"))
	started := fakeEvent(1, events.RunStarted, events.RunStartedPayload{NodeCount: 1})
	started.RunID = events.RunID(other)
	if err := w.Append(started); err != nil {
		t.Fatal(err)
	}
	defer w.Close() // a writer that holds the run lock: another process runs it
	_, body = do(t, ts, "POST", "/runs/"+other+"/cancel", "", true)
	if err := json.Unmarshal([]byte(body), &doc); err != nil || doc.Run != (inactiveRun{ID: other, Status: "running"}) {
		t.Fatalf("running elsewhere %s", body)
	}

	f := newCancelFixture(t, true)
	f.detached = true
	id, nodeCtx := f.startRun(t)
	if answer := postCancel(t, f.ts, id); answer.Status != http.StatusConflict || answer.Error.Code != codeRunNotActive {
		t.Fatalf("without a handle %+v", answer)
	}
	if nodeCtx.Err() != nil {
		t.Fatal("a refused cancel cancelled the run")
	}
	f.interrupt(run.CancelCause{Reason: run.CancelInterrupt})
	close(f.node.release)
	f.awaitEnd(t, id)
}

// 404 for an unknown or refused ID and 422 for a newer schema, as GET /runs/{id}.
func TestCancelRouteOfAnUnknownOrUnreadableRunAnswersAsGet(t *testing.T) {
	s, ts := newServer(t, nil)
	for _, id := range []string{"44444444-4444-4444-8444-444444444444", "not-a-run-id"} {
		if answer := postCancel(t, ts, id); answer.Status != http.StatusNotFound || answer.Error.Code != "not_found" {
			t.Fatalf("%s: %+v", id, answer)
		}
	}
	writeStoredRun(t, s.Store, []events.Event{fakeEvent(1, events.RunStarted, events.RunStartedPayload{NodeCount: 1})})
	path := filepath.Join(s.Store.Dir, runID, "events.jsonl")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	newer := strings.ReplaceAll(string(data), fmt.Sprintf(`"event_schema_version":%d`, events.SchemaVersion), fmt.Sprintf(`"event_schema_version":%d`, events.SchemaVersion+1))
	if err := os.WriteFile(path, []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	if answer := postCancel(t, ts, runID); answer.Status != http.StatusUnprocessableEntity || answer.Error.Code != codeUnsupportedSchema {
		t.Fatalf("newer schema %+v", answer)
	}
}

// The route sits behind the same token and Host check, writes no CORS header
// and refuses any request body.
func TestCancelRouteRequiresTokenHostAndAnEmptyBody(t *testing.T) {
	f := newCancelFixture(t, true)
	id, nodeCtx := f.startRun(t)
	if resp, _ := do(t, f.ts, "POST", "/runs/"+id+"/cancel", "", false); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("without token: %d", resp.StatusCode)
	}
	for _, body := range []string{"{}", `{"reason":"interrupt"}`, " "} {
		resp, text := do(t, f.ts, "POST", "/runs/"+id+"/cancel", body, true)
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(text, `"bad_request"`) {
			t.Fatalf("body %q: %d %s", body, resp.StatusCode, text)
		}
	}
	f.s.ExpectHost("127.0.0.1:1")
	resp, _ := do(t, f.ts, "POST", "/runs/"+id+"/cancel", "", true)
	if resp.StatusCode != http.StatusMisdirectedRequest {
		t.Fatalf("host mismatch: %d", resp.StatusCode)
	}
	for k := range resp.Header {
		if strings.HasPrefix(strings.ToLower(k), "access-control-") {
			t.Fatalf("CORS header %s written", k)
		}
	}
	if nodeCtx.Err() != nil {
		t.Fatal("a refused request cancelled the run")
	}
	f.s.ExpectHost("")
	f.interrupt(run.CancelCause{Reason: run.CancelInterrupt})
	close(f.node.release)
	f.awaitEnd(t, id)
}

// 500 cancel_not_recorded when the store cannot record the fact: the route
// does not cancel the run, a repeat is refused the same way, and the store
// holds no cancel_requested (ADR-0079 decision 3).
//
// roadmap: F3.4-AC2
func TestCancelRouteThatCannotStoreTheFactIs500AndCancelsNothing(t *testing.T) {
	f := newCancelFixture(t, true)
	f.failCancel = true
	id, nodeCtx := f.startRun(t)
	answer := postCancel(t, f.ts, id)
	if answer.Status != http.StatusInternalServerError || answer.Error.Code != codeCancelNotRecorded || answer.Cancel != nil {
		t.Fatalf("answer %+v", answer)
	}
	<-nodeCtx.Done() // the store failure stops the run (ADR-0019), without a typed cause
	if reason, typed := run.ReasonOf(context.Cause(nodeCtx)); typed {
		t.Fatalf("the run was cancelled with %s", reason)
	}
	close(f.node.release)
	f.awaitEnd(t, id)
	if repeat := postCancel(t, f.ts, id); repeat.Status != http.StatusInternalServerError || repeat.Error.Code != codeCancelNotRecorded {
		t.Fatalf("repeat %+v", repeat)
	}
	if facts := storedCancelFacts(t, f.s, id); len(facts) != 0 {
		t.Fatalf("stored %+v", facts)
	}
}
