package api

import (
	"context"
	"net/http"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// POST /runs/{id}/resume (F3.3 FR8, ADR-0070). The route steers: every
// precondition, the plan and the execution belong to the ResumeFunc.

const (
	codeShuttingDown = "shutting_down"
	codeResumeLocked = "E_RESUME_LOCKED"
)

// ResumeRequest is what POST /runs/{id}/resume asks a ResumeFunc to resume.
// Approve, Reject and Retry name nodes, as the flags of `runs resume` do.
type ResumeRequest struct {
	RunID                  string
	Approve, Reject, Retry []string
	// Cancel is the run's cancel handle, as StartRequest.Cancel.
	Cancel *runtime.CancelHandle
}

// ResumeWarning is one warning of an accepted resume, as `runs resume --json`
// gives it.
type ResumeWarning struct {
	Code string `json:"code"`
	PIDs []int  `json:"pids"`
	Text string `json:"text"`
}

// RefusedValue is one value a refused resume names; NodeID is empty for a graph
// input.
type RefusedValue struct {
	NodeID string `json:"node_id,omitempty"`
	Port   string `json:"port"`
	SHA256 string `json:"sha256,omitempty"`
}

// RefusedPath is one workspace path a refused resume names.
type RefusedPath struct {
	NodeID     string `json:"node_id"`
	Path       string `json:"path"`
	AcceptedBy string `json:"accepted_by,omitempty"`
}

// RefusedStep is what naming one uncertain node in "retry" does besides running
// it: the worktree it deletes and the decision the node asks for again.
type RefusedStep struct {
	NodeID          string `json:"node_id"`
	DeletesWorktree string `json:"deletes_worktree,omitempty"`
	Decision        string `json:"decision,omitempty"`
}

// ResumeAvailability says whether this server can attempt to resume an
// interrupted run (F3.3a). Available is not a promise: every precondition of a
// resume is checked, and refused by code, when one is asked for.
type ResumeAvailability struct {
	Available bool `json:"available"`
	// Reason says why not; empty when Available.
	Reason ResumeUnavailableReason `json:"reason,omitempty"`
}

// ResumeUnavailableReason is why no resume of a run can be attempted.
type ResumeUnavailableReason string

// The reasons of ResumeAvailability.
const (
	// ResumeNotStored: the run did not store what a resume needs (--resumable).
	ResumeNotStored ResumeUnavailableReason = "not_resumable"
	// ResumeUnreadable: what the run stored for a resume cannot be read.
	ResumeUnreadable ResumeUnavailableReason = "unreadable"
	// ResumeUnsupportedPlatform: resume does not run on this platform.
	ResumeUnsupportedPlatform ResumeUnavailableReason = "unsupported_platform"
)

// ResumedRun is how a ResumeFunc hands the run it resumes to the server.
type ResumedRun struct {
	slot     *Slot
	warnings []ResumeWarning
}

// Open makes the run live under its ID with its recorded log, which is not
// empty. Call it once every precondition holds and before anything is appended.
func (r *ResumedRun) Open(recorded []events.Event, warnings []ResumeWarning) {
	r.warnings = warnings
	r.slot.open(recorded)
}

// Withdraw takes an Open back while nothing was appended, and does nothing
// otherwise. A ResumeFunc calls it before it releases the run lock, so that the
// hub never shows a resume another one could already have replaced.
func (r *ResumedRun) Withdraw() {
	if r.slot != nil {
		r.slot.discard()
	}
}

// Sink takes each event the resume appended, after it is durable.
func (r *ResumedRun) Sink(e events.Event) error { return r.slot.Sink(e) }

// ResumeFunc resumes one interrupted run to its end. It returns an error only
// if nothing was appended (a *StartError), if it appended and then started no
// node (a *StoppedError), or if the run could not be persisted (a
// *StorageError). It calls Withdraw before it releases the run lock. Like a
// StartFunc it calls BeginRun before it writes, then
// ResumedRun.Open, and asks decisions for the human nodes the request does not
// decide.
type ResumeFunc func(ctx context.Context, request ResumeRequest, resumed *ResumedRun, decisions runtime.DecisionProvider) error

type resumeBody struct {
	Approve []string `json:"approve"`
	Reject  []string `json:"reject"`
	Retry   []string `json:"retry"`
}

type resumeAccepted struct {
	RunID    string          `json:"run_id"`
	Warnings []ResumeWarning `json:"warnings"`
}

func (s *Server) resumeRun(w http.ResponseWriter, r *http.Request) {
	var body resumeBody
	if !readJSON(w, r, &body) {
		return
	}
	id := r.PathValue("id")
	if s.Resume == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "this server cannot resume runs")
		return
	}
	// The run lock refuses it too; asking the hub first says why.
	if live, ok := s.Hub.Live(id); ok && !live.Finished() {
		writeError(w, http.StatusConflict, codeResumeLocked, codeResumeLocked+": this server is executing the run")
		return
	}
	slot := s.Hub.NewSlot(nil)
	slot.cancel = runtime.NewCancelHandle()
	resumed := &ResumedRun{slot: slot, warnings: []ResumeWarning{}}
	request := ResumeRequest{RunID: id, Approve: body.Approve, Reject: body.Reject, Retry: body.Retry, Cancel: slot.cancel}
	s.dispatch(w, r, backgroundRun{
		slot:     slot,
		work:     func(ctx context.Context) error { return s.Resume(ctx, request, resumed, s.Hub) },
		accepted: func() any { return resumeAccepted{RunID: id, Warnings: resumed.warnings} },
	})
}
