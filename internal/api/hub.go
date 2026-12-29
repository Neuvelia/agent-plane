// Package api serves the local, loopback-only control API (ADR-0019). It
// observes and steers runs; it never schedules, retries or decides state.
package api

import (
	"context"
	"errors"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"sync"
	"unicode/utf8"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// Errors returned by Submit; the HTTP layer maps them to status codes.
var (
	ErrNotPending     = errors.New("no pending approval for this run and node run")
	ErrInvalidComment = errors.New("comment is too long or not valid UTF-8")
)

// PendingApproval is what the approvals inbox shows. BlastRadius is the
// engine-computed level of the request (F3.9d, ADR-0078), absent when the
// engine did not compute one; clients render it and never derive it.
type PendingApproval struct {
	RunID       string                   `json:"run_id"`
	NodeID      string                   `json:"node_id"`
	NodeRunID   events.NodeRunID         `json:"node_run_id"`
	Prompt      string                   `json:"prompt"`
	Context     []events.ApprovalContext `json:"context"`
	BlastRadius *events.BlastRadius      `json:"blast_radius,omitempty"`
}

// Recorded is the first decision for a node run. It is returned unchanged for
// every later attempt, which is what makes decisions idempotent.
type Recorded struct {
	Decision string `json:"decision"`
	Comment  string `json:"comment,omitempty"`
}

type pending struct {
	info PendingApproval
	ch   chan run.Decision
}

// LiveRun holds the retained events of a run started by this process so
// streams can replay from sequence zero and then follow without gaps.
type LiveRun struct {
	mu      sync.Mutex
	id      string
	events  []events.Event
	done    bool
	err     string // set when the run could not be persisted; the run is stopped
	stopped string // set when a resume stopped before it started any node
	changed chan struct{}
	// cancel stops the run with the cause user_cancel (ADR-0079); nil when the
	// StartFunc offers no cancel.
	cancel *runtime.CancelHandle
	// prior is the entry this one took the place of; withdrawn marks an open
	// that appended nothing. Both are guarded by Hub.mu.
	prior     *LiveRun
	withdrawn bool
}

// Finished reports whether the run gets no further event: it reached
// run_finished, failed to persist or stopped without ending.
func (r *LiveRun) Finished() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.done
}

// Err is the persistence failure that stopped the run, or "".
func (r *LiveRun) Err() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}

func (r *LiveRun) fail(msg string) {
	r.mu.Lock()
	r.err = msg
	r.done = true
	old := r.changed
	r.changed = make(chan struct{})
	r.mu.Unlock()
	close(old)
}

// stop ends the streams of a resume that started no node, with why.
func (r *LiveRun) stop(msg string) {
	r.mu.Lock()
	r.stopped = msg
	r.done = true
	old := r.changed
	r.changed = make(chan struct{})
	r.mu.Unlock()
	close(old)
}

// Stopped is why a resume of the run started no node, or "".
func (r *LiveRun) Stopped() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stopped
}

// end closes the streams of a run that will get no further event.
func (r *LiveRun) end() {
	r.mu.Lock()
	r.done = true
	old := r.changed
	r.changed = make(chan struct{})
	r.mu.Unlock()
	close(old)
}

func (r *LiveRun) append(e events.Event) {
	r.mu.Lock()
	r.events = append(r.events, e)
	if e.Type == events.RunFinished {
		r.done = true
	}
	old := r.changed
	r.changed = make(chan struct{})
	r.mu.Unlock()
	close(old)
}

// From returns events at index >= from, whether the run has finished, and a
// channel closed on the next change. Callers loop: read, send, wait.
func (r *LiveRun) From(from int) ([]events.Event, bool, <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []events.Event
	if from < len(r.events) {
		out = append(out, r.events[from:]...)
	}
	return out, r.done, r.changed
}

// Hub tracks live runs and pending approvals. It implements
// runtime.DecisionProvider for every run served by this process.
type Hub struct {
	mu      sync.Mutex
	runs    map[string]*LiveRun
	pending map[waitKey]*pending
	decided map[waitKey]Recorded
	// afterRegister is a test seam called once a wait is registered and before
	// Decide blocks. It is nil in production.
	afterRegister func()
	registered    chan struct{} // closed and replaced whenever an approval registers
}

// waitKey names one waiting node run. A resumed run takes its node run IDs from
// its log, so they are unique only within a run; a repeat from another run is
// "not pending" (404) and never reveals a decision.
type waitKey struct {
	runID     string
	nodeRunID events.NodeRunID
}

func NewHub() *Hub {
	return &Hub{runs: map[string]*LiveRun{}, pending: map[waitKey]*pending{}, decided: map[waitKey]Recorded{}, registered: make(chan struct{})}
}

// Slot is a run that has been requested but whose ID is not known until its
// first event. Sink is the runtime.Options.Persist hook. A resumed run is known
// before that: open gives it the events it already has.
type Slot struct {
	hub     *Hub
	next    func(events.Event) error
	live    *LiveRun
	cancel  *runtime.CancelHandle
	Started chan struct{}
	once    sync.Once
	runID   string
}

// NewSlot chains an optional downstream sink (the run store) before the hub so
// anything the hub can show is already durable.
func (h *Hub) NewSlot(next func(events.Event) error) *Slot {
	return &Slot{hub: h, next: next, Started: make(chan struct{})}
}

// RunID is valid after Started is closed.
func (s *Slot) RunID() string { return s.runID }

func (s *Slot) Sink(e events.Event) error {
	var err error
	if s.next != nil {
		err = s.next(e)
	}
	s.once.Do(func() {
		s.runID = string(e.RunID)
		if s.live == nil {
			s.register(s.runID, nil)
		}
		s.hub.keep(s.live)
		close(s.Started)
	})
	s.live.append(e)
	return err
}

// register makes the run visible under runID with the events it already has.
func (s *Slot) register(runID string, prior []events.Event) {
	s.live = &LiveRun{id: runID, events: append([]events.Event{}, prior...), changed: make(chan struct{}), cancel: s.cancel}
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	s.live.prior = s.hub.runs[runID]
	s.hub.runs[runID] = s.live
}

// open registers an interrupted run before anything is appended to it, so that
// no stream can see a new event of it without the hub serving the whole log.
// prior is the recorded log and is not empty.
func (s *Slot) open(prior []events.Event) { s.register(string(prior[0].RunID), prior) }

// discard takes back an open whose run appended nothing: streams that followed
// it end after the recorded log, and the hub is as it was. An entry that is no
// longer this slot's is left alone, and a withdrawn entry is never put back,
// whatever order two resumes of a run end in.
func (s *Slot) discard() {
	select {
	case <-s.Started:
		return
	default:
	}
	if s.live == nil {
		return
	}
	s.hub.withdraw(s.live)
	s.live.end()
}

// withdraw replaces entry, if it is the current one, by the latest entry
// before it that was not withdrawn itself.
func (h *Hub) withdraw(entry *LiveRun) {
	h.mu.Lock()
	defer h.mu.Unlock()
	entry.withdrawn = true
	if h.runs[entry.id] != entry {
		return
	}
	prior := entry.prior
	for prior != nil && prior.withdrawn {
		prior = prior.prior
	}
	if prior == nil {
		delete(h.runs, entry.id)
		return
	}
	h.runs[entry.id] = prior
}

// keep drops what entry replaced: a run that appended an event cannot be
// withdrawn, so no earlier log has to be retained for it.
func (h *Hub) keep(entry *LiveRun) {
	h.mu.Lock()
	defer h.mu.Unlock()
	entry.prior = nil
}

// Stop marks a resume that stopped before it started any node.
func (s *Slot) Stop(why string) {
	select {
	case <-s.Started:
		s.live.stop(why)
	default:
	}
}

// close ends the streams of a run whose work has returned: a run that a hangup
// suspended appends no run_finished (ADR-0091).
func (s *Slot) close() {
	select {
	case <-s.Started:
		s.live.end()
	default:
	}
}

// Fail marks the run as stopped by a persistence failure. Streams end with an
// error event instead of pretending the run completed.
func (s *Slot) Fail(err error) {
	select {
	case <-s.Started:
		s.live.fail(err.Error())
	default:
	}
}

// Live returns the in-memory run, if this process started it.
func (h *Hub) Live(runID string) (*LiveRun, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r, ok := h.runs[runID]
	return r, ok
}

// WaitPending blocks until at least n approvals are pending or ctx ends. It
// lets tests and callers wait on a fact instead of polling.
func (h *Hub) WaitPending(ctx context.Context, n int) error {
	for {
		h.mu.Lock()
		have, changed := len(h.pending), h.registered
		h.mu.Unlock()
		if have >= n {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Pending lists approvals that are waiting right now.
func (h *Hub) Pending() []PendingApproval {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]PendingApproval, 0, len(h.pending))
	for _, p := range h.pending {
		out = append(out, p.info)
	}
	return out
}

// Decide implements runtime.DecisionProvider.
func (h *Hub) Decide(ctx context.Context, req run.ApprovalRequest) (run.Decision, error) {
	p := &pending{ch: make(chan run.Decision, 1), info: PendingApproval{RunID: string(req.RunID), NodeID: req.NodeID, NodeRunID: req.NodeRunID, Prompt: req.Prompt, Context: append([]events.ApprovalContext{}, req.Context...), BlastRadius: req.BlastRadius.Clone()}}
	key := waitKey{string(req.RunID), req.NodeRunID}
	h.mu.Lock()
	// A node run that waits has no decision: one this server took before the
	// run was interrupted, and whose record was lost, must not answer it.
	delete(h.decided, key)
	h.pending[key] = p
	old := h.registered
	h.registered = make(chan struct{})
	hook := h.afterRegister
	h.mu.Unlock()
	close(old)
	if hook != nil {
		hook()
	}
	select {
	case d := <-p.ch:
		return d, nil
	case <-ctx.Done():
		h.mu.Lock()
		defer h.mu.Unlock()
		// A decision accepted by Submit before cancellation took effect must
		// not be lost: the client was told it was recorded.
		select {
		case d := <-p.ch:
			return d, nil
		default:
		}
		delete(h.pending, key)
		return run.Decision{}, ctx.Err()
	}
}

// Submit records the first decision for a node run. A repeat returns the
// original decision with already=true and changes nothing. The run ID must
// match, so a stale link can never approve a different run.
func (h *Hub) Submit(runID string, nodeRunID events.NodeRunID, approve bool, comment string) (rec Recorded, already bool, err error) {
	if len(comment) > events.MaxApprovalComment || !utf8.ValidString(comment) {
		return Recorded{}, false, ErrInvalidComment
	}
	key := waitKey{runID, nodeRunID}
	h.mu.Lock()
	defer h.mu.Unlock()
	if prior, ok := h.decided[key]; ok {
		return prior, true, nil
	}
	p, ok := h.pending[key]
	if !ok {
		return Recorded{}, false, ErrNotPending
	}
	verdict := events.ApprovalRejected
	if approve {
		verdict = events.ApprovalApproved
	}
	rec = Recorded{Decision: verdict, Comment: comment}
	h.decided[key] = rec
	delete(h.pending, key)
	p.ch <- run.Decision{Approve: approve, Comment: comment}
	return rec, false, nil
}
