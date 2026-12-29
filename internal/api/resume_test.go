package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	goruntime "runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// F3.3 FR8: what the server does around a ResumeFunc. The route against the
// command is tested in cmd/tarmind.

func recordedLog() []events.Event {
	return []events.Event{
		{Type: events.RunStarted, RunID: runID, Sequence: 1, Payload: events.RunStartedPayload{NodeCount: 1}},
		{Type: events.NodeStarted, RunID: runID, Sequence: 2, NodeID: "a", Payload: events.NodeStartedPayload{}},
	}
}

func resumeServer(t *testing.T, resume ResumeFunc) (*Server, *httptest.Server) {
	t.Helper()
	s, ts := newServer(t, nil)
	s.Resume = resume
	return s, ts
}

func postResume(t *testing.T, ts *httptest.Server, body string) (int, string) {
	t.Helper()
	response, text := do(t, ts, "POST", "/runs/"+runID+"/resume", body, true)
	return response.StatusCode, text
}

// A resumed run is live under its ID with its whole log before it appends, and
// streams opened then follow it.
func TestResumedRunServesItsRecordedLog(t *testing.T) {
	proceed := make(chan struct{})
	s, ts := resumeServer(t, func(_ context.Context, request ResumeRequest, resumed *ResumedRun, _ runtime.DecisionProvider) error {
		if request.RunID != runID || strings.Join(request.Retry, ",") != "a" || request.Cancel == nil {
			return errors.New("wrong request")
		}
		resumed.Open(recordedLog(), []ResumeWarning{{Code: "no_record", PIDs: []int{}, Text: "t"}})
		if err := resumed.Sink(events.Event{Type: events.RunResumed, RunID: runID, Sequence: 3, Payload: events.RunResumedPayload{RuntimeVersion: "v", Kept: []string{}, Pending: []string{}, Uncertain: []string{}, Retried: []string{}, Waiting: []string{}}}); err != nil {
			return err
		}
		<-proceed
		return resumed.Sink(events.Event{Type: events.RunFinished, RunID: runID, Sequence: 4, Payload: events.RunFinishedPayload{Status: "succeeded"}})
	})
	status, body := postResume(t, ts, `{"retry":["a"]}`)
	if status != http.StatusAccepted || !strings.Contains(body, `"run_id":"`+runID+`"`) || !strings.Contains(body, `"warnings":[{"code":"no_record","pids":[],"text":"t"}]`) {
		t.Fatalf("%d %s", status, body)
	}
	if status, body := postResume(t, ts, `{}`); status != http.StatusConflict || !strings.Contains(body, codeResumeLocked) {
		t.Fatalf("%d %s", status, body)
	}
	live, _ := s.Hub.Live(runID)
	batch, done, _ := live.From(0)
	if len(batch) != 3 || done {
		t.Fatalf("%d events, done %v", len(batch), done)
	}
	close(proceed)
	_, stream := do(t, ts, "GET", "/runs/"+runID+"/events", "", true)
	if strings.Count(stream, "id: ") != 4 || !strings.Contains(stream, "id: 1\n") || !strings.Contains(stream, "event: end") {
		t.Fatalf("%q", stream)
	}
}

// A resume that appends nothing leaves the hub as it was and ends the streams
// that followed it after the recorded log.
func TestResumeThatAppendsNothingLeavesTheHub(t *testing.T) {
	var followed *LiveRun
	s, ts := resumeServer(t, nil)
	s.Resume = func(_ context.Context, _ ResumeRequest, resumed *ResumedRun, _ runtime.DecisionProvider) error {
		resumed.Open(recordedLog(), nil)
		followed, _ = s.Hub.Live(runID)
		return &StartError{Status: http.StatusConflict, Code: "E_RESUME_ORPHAN_ALIVE", Message: "m", PIDs: []int{7},
			Nodes: []string{"a"}, Values: []RefusedValue{{Port: "p"}}, Paths: []RefusedPath{{NodeID: "a", Path: "x"}}}
	}
	status, body := postResume(t, ts, `{}`)
	want := `{"error":{"code":"E_RESUME_ORPHAN_ALIVE","message":"m"},"nodes":["a"],"pids":[7],"values":[{"port":"p"}],"paths":[{"node_id":"a","path":"x"}]}`
	if status != http.StatusConflict || strings.TrimSpace(body) != want {
		t.Fatalf("%d %s", status, body)
	}
	if _, ok := s.Hub.Live(runID); ok {
		t.Fatal("the run stayed in the hub")
	}
	if batch, done, _ := followed.From(0); len(batch) != 2 || !done {
		t.Fatalf("%d events, done %v", len(batch), done)
	}
}

// The entry of a run this server itself executed comes back.
func TestResumeThatAppendsNothingKeepsTheEarlierRun(t *testing.T) {
	s, ts := resumeServer(t, func(_ context.Context, _ ResumeRequest, resumed *ResumedRun, _ runtime.DecisionProvider) error {
		resumed.Open(recordedLog(), nil)
		return &StorageError{Err: errors.New("disk full")}
	})
	slot := s.Hub.NewSlot(nil)
	if err := slot.Sink(events.Event{Type: events.RunStarted, RunID: runID}); err != nil {
		t.Fatal(err)
	}
	slot.Fail(errors.New("lost"))
	earlier, _ := s.Hub.Live(runID)
	if status, body := postResume(t, ts, `{}`); status != http.StatusInternalServerError {
		t.Fatalf("%d %s", status, body)
	}
	if now, _ := s.Hub.Live(runID); now != earlier {
		t.Fatal("the earlier run was replaced")
	}
}

func TestResumeIsRefusedWhileDrainingOrWithoutAResumer(t *testing.T) {
	s, ts := resumeServer(t, nil)
	if status, body := postResume(t, ts, `{}`); status != http.StatusServiceUnavailable {
		t.Fatalf("%d %s", status, body)
	}
	s.Resume = func(context.Context, ResumeRequest, *ResumedRun, runtime.DecisionProvider) error {
		t.Error("a resume was started while draining")
		return nil
	}
	s.mu.Lock()
	s.draining = true
	s.mu.Unlock()
	if status, body := postResume(t, ts, `{}`); status != http.StatusServiceUnavailable || !strings.Contains(body, "shutting_down") {
		t.Fatalf("%d %s", status, body)
	}
}

// A client that leaves before the resume began abandons it.
func TestResumeAbandonedByItsClientDoesNotBegin(t *testing.T) {
	entered, began := make(chan struct{}), make(chan error, 1)
	_, ts := resumeServer(t, func(ctx context.Context, _ ResumeRequest, _ *ResumedRun, _ runtime.DecisionProvider) error {
		close(entered)
		<-ctx.Done()
		err := BeginRun(ctx)
		began <- err
		return err
	})
	ctx, leave := context.WithCancel(context.Background())
	request, _ := http.NewRequestWithContext(ctx, "POST", ts.URL+"/runs/"+runID+"/resume", strings.NewReader(`{}`))
	request.Header.Set("Authorization", "Bearer "+token)
	go func() {
		if response, err := http.DefaultClient.Do(request); err == nil {
			_ = response.Body.Close()
		}
	}()
	select {
	case <-entered:
	case <-time.After(30 * time.Second):
		t.Fatal("the resume did not start")
	}
	leave()
	select {
	case err := <-began:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("BeginRun = %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the resume was not abandoned")
	}
}

// A decision this server took before the run was interrupted does not answer
// the new wait of the same node run.
func TestANewWaitForgetsTheEarlierDecision(t *testing.T) {
	hub := NewHub()
	ask := func() (context.CancelFunc, chan run.Decision) {
		ctx, cancel := context.WithCancel(context.Background())
		decided := make(chan run.Decision, 1)
		go func() {
			d, err := hub.Decide(ctx, run.ApprovalRequest{RunID: runID, NodeID: "ask", NodeRunID: "n"})
			if err == nil {
				decided <- d
			}
		}()
		wait, done := context.WithTimeout(context.Background(), 30*time.Second)
		defer done()
		if err := hub.WaitPending(wait, 1); err != nil {
			t.Fatal(err)
		}
		return cancel, decided
	}
	cancel, first := ask()
	defer cancel()
	if _, _, err := hub.Submit(runID, "n", false, "old"); err != nil {
		t.Fatal(err)
	}
	<-first
	again, second := ask()
	defer again()
	record, already, err := hub.Submit(runID, "n", true, "new")
	if err != nil || already || record.Comment != "new" {
		t.Fatalf("%+v %v %v", record, already, err)
	}
	if d := <-second; !d.Approve {
		t.Fatal("the old decision answered")
	}
}

// forcedResume opens the run after both resumes passed the hub check, the
// second one after the first: the order the run lock allows.
type forcedResume struct {
	withdraws, accepted bool
	calls               atomic.Int32
	bothIn, firstOpen   chan struct{}
	firstMayReturn      chan struct{}
	// testOver frees the handlers of a test that failed, for which the server
	// would wait when it closes.
	testOver chan struct{}
}

func (f *forcedResume) await(signal <-chan struct{}) {
	select {
	case <-signal:
	case <-f.testOver:
	}
}

func (f *forcedResume) resume(_ context.Context, _ ResumeRequest, resumed *ResumedRun, _ runtime.DecisionProvider) error {
	refusal := &StartError{Status: http.StatusConflict, Code: "refused", Message: "m"}
	if f.calls.Add(1) == 1 {
		f.await(f.bothIn)
		resumed.Open(recordedLog(), nil)
		if f.withdraws { // before the run lock is released
			resumed.Withdraw()
		}
		close(f.firstOpen)
		f.await(f.firstMayReturn)
		return refusal
	}
	close(f.bothIn)
	f.await(f.firstOpen)
	resumed.Open(recordedLog(), nil)
	if f.accepted {
		return resumed.Sink(events.Event{Type: events.RunFinished, RunID: runID, Sequence: 3, Payload: events.RunFinishedPayload{Status: "succeeded"}})
	}
	f.await(f.firstMayReturn) // the first resume has answered
	resumed.Withdraw()
	return refusal
}

// A refused resume takes back only its own entry, whatever the next resume of
// the run did meanwhile.
func TestARefusedResumeLeavesTheEntryOfTheNextOne(t *testing.T) {
	for name, c := range map[string]struct{ withdraws, accepted bool }{
		"next accepted":                      {withdraws: true, accepted: true},
		"next accepted, late discard":        {withdraws: false, accepted: true},
		"next refused after the first ended": {withdraws: true, accepted: false},
	} {
		t.Run(name, func(t *testing.T) {
			f := &forcedResume{withdraws: c.withdraws, accepted: c.accepted,
				bothIn: make(chan struct{}), firstOpen: make(chan struct{}), firstMayReturn: make(chan struct{}), testOver: make(chan struct{})}
			s, ts := resumeServer(t, f.resume)
			t.Cleanup(func() { close(f.testOver) })
			first := postFirst(t, ts, f)
			second := postInBackground(ts)
			if c.accepted {
				awaitAnswer(t, second)
				close(f.firstMayReturn)
				awaitAnswer(t, first)
			} else {
				select {
				case <-f.firstOpen:
				case err := <-second:
					t.Fatalf("the second resume ended first: %v", err)
				}
				close(f.firstMayReturn)
				awaitAnswer(t, first)
				awaitAnswer(t, second)
			}
			live, listed := s.Hub.Live(runID)
			if listed != c.accepted {
				t.Fatalf("listed=%v", listed)
			}
			if batch, done := entryOf(live); c.accepted && (len(batch) != 3 || !done) {
				t.Fatalf("%d events, done %v", len(batch), done)
			}
		})
	}
}

// postInBackground sends a resume from another goroutine, which must not end
// the test: the channel always gets the failure of the request, or nil.
func postInBackground(ts *httptest.Server) <-chan error {
	answered := make(chan error, 1)
	go func() {
		request, err := http.NewRequest("POST", ts.URL+"/runs/"+runID+"/resume", strings.NewReader(`{}`))
		if err != nil {
			answered <- err
			return
		}
		request.Header.Set("Authorization", "Bearer "+token)
		response, err := http.DefaultClient.Do(request)
		if err == nil {
			err = response.Body.Close()
		}
		answered <- err
	}()
	return answered
}

func awaitAnswer(t *testing.T, answered <-chan error) {
	t.Helper()
	if err := <-answered; err != nil {
		t.Fatal(err)
	}
}

// postFirst sends the first resume and waits until it is in its ResumeFunc, so
// that the next request is the second one.
func postFirst(t *testing.T, ts *httptest.Server, f *forcedResume) <-chan error {
	t.Helper()
	answered := postInBackground(ts)
	deadline := time.After(30 * time.Second)
	for f.calls.Load() == 0 {
		select {
		case <-deadline:
			t.Fatal("the first resume did not start")
		default:
			goruntime.Gosched()
		}
	}
	return answered
}

func entryOf(live *LiveRun) ([]events.Event, bool) {
	if live == nil {
		return nil, false
	}
	batch, done, _ := live.From(0)
	return batch, done
}

// A resumed run takes its node run IDs from its log, so two runs can wait under
// the same one; each keeps its own approval.
func TestApprovalsOfTwoRunsWithOneNodeRunIDStayApart(t *testing.T) {
	hub := NewHub()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	answers := map[string]chan run.Decision{"first": make(chan run.Decision, 1), "second": make(chan run.Decision, 1)}
	for n, id := range []string{"first", "second"} {
		go func() {
			if d, err := hub.Decide(ctx, run.ApprovalRequest{RunID: events.RunID(id), NodeID: "ask", NodeRunID: "n"}); err == nil {
				answers[id] <- d
			}
		}()
		if err := hub.WaitPending(ctx, n+1); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"first", "second"} {
		if _, already, err := hub.Submit(id, "n", true, id); err != nil || already {
			t.Fatalf("%s: %v %v", id, already, err)
		}
		if d := <-answers[id]; d.Comment != id {
			t.Fatalf("%s answered with %q", id, d.Comment)
		}
	}
	if record, already, err := hub.Submit("first", "n", false, ""); err != nil || !already || record.Comment != "first" {
		t.Fatalf("%+v %v %v", record, already, err)
	}
	if _, _, err := hub.Submit("third", "n", false, ""); !errors.Is(err, ErrNotPending) {
		t.Fatalf("%v", err)
	}
}

// A first append that fails releases the run lock before the resume withdraws,
// so the next one can open over it and end later. Neither entry comes back.
func TestAWithdrawnEntryIsNeverRestored(t *testing.T) {
	hub := NewHub()
	first, second := hub.NewSlot(nil), hub.NewSlot(nil)
	first.open(recordedLog())
	second.open(recordedLog())
	first.discard()
	second.discard()
	if _, listed := hub.Live(runID); listed {
		t.Fatal("a withdrawn entry was restored")
	}
}

// A cancel that reaches an entry just withdrawn says that nothing runs.
func TestCancelOfAWithdrawnResume(t *testing.T) {
	slot := NewHub().NewSlot(nil)
	slot.open(recordedLog())
	live := slot.live
	slot.discard()
	answer := httptest.NewRecorder()
	writeLiveFinished(context.Background(), answer, live)
	if answer.Code != http.StatusConflict || !strings.Contains(answer.Body.String(), codeRunNotActive) {
		t.Fatalf("%d %q", answer.Code, answer.Body.String())
	}
}

// A new wait keeps what was decided for another run under the same node run ID.
func TestANewWaitKeepsTheDecisionOfAnotherRun(t *testing.T) {
	hub := NewHub()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ask := func(id events.RunID) {
		go func() { _, _ = hub.Decide(ctx, run.ApprovalRequest{RunID: id, NodeID: "ask", NodeRunID: "n"}) }()
		if err := hub.WaitPending(ctx, 1); err != nil {
			t.Fatal(err)
		}
	}
	ask("first")
	if _, _, err := hub.Submit("first", "n", true, "kept"); err != nil {
		t.Fatal(err)
	}
	ask("second")
	if record, already, err := hub.Submit("first", "n", false, ""); err != nil || !already || record.Comment != "kept" {
		t.Fatalf("%+v %v %v", record, already, err)
	}
}

// A resume that appended and then started no node is not live, says why to its
// streams and does not keep the log it replaced once it appended.
func TestResumeThatStoppedAfterItsFirstEvent(t *testing.T) {
	var earlier *LiveRun
	s, ts := resumeServer(t, func(_ context.Context, _ ResumeRequest, resumed *ResumedRun, _ runtime.DecisionProvider) error {
		resumed.Open(recordedLog(), nil)
		if err := resumed.Sink(events.Event{Type: events.NodeStarted, RunID: runID, Sequence: 3, NodeID: "a", Payload: events.NodeStartedPayload{}}); err != nil {
			return err
		}
		return &StoppedError{Message: "the ref could not be reset"}
	})
	slot := s.Hub.NewSlot(nil)
	slot.open(recordedLog())
	earlier, _ = s.Hub.Live(runID)
	earlier.end()
	if status, body := postResume(t, ts, `{}`); status != http.StatusAccepted {
		t.Fatalf("%d %s", status, body)
	}
	_, stream := do(t, ts, "GET", "/runs/"+runID+"/events", "", true)
	live, _ := s.Hub.Live(runID)
	if !strings.Contains(stream, "event: error") || !strings.Contains(stream, `"code":"resume_stopped"`) || !live.Finished() {
		t.Fatalf("%q", stream)
	}
	s.Hub.mu.Lock()
	defer s.Hub.mu.Unlock()
	if live == earlier || live.prior != nil {
		t.Fatal("the replaced log is retained")
	}
}
