package api

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// Error codes of POST /runs/{id}/cancel (ADR-0079 decision 2).
const (
	codeRunFinished       = "run_finished"
	codeRunNotActive      = "run_not_active"
	codeCancelNotRecorded = "cancel_not_recorded"
)

// cancelAccepted is the 202 body: the cancel is on disk, or one was already.
type cancelAccepted struct {
	RunID            string `json:"run_id"`
	Reason           string `json:"reason"`
	AlreadyRequested bool   `json:"already_requested"`
}

// finishedRun is the run of a 409 run_finished, as its run_finished recorded it.
type finishedRun struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Reason string `json:"reason"`
}

// inactiveRun is the run of a 409 run_not_active, as the store reports it.
type inactiveRun struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

// cancelRun answers POST /runs/{id}/cancel (ADR-0079). It never writes an
// event: the run's own emitter records cancel_requested before the run is
// cancelled, and the route answers 202 only once that fact is durable. The
// outcome of the stop arrives on the event stream.
func (s *Server) cancelRun(w http.ResponseWriter, r *http.Request) {
	if !readEmptyBody(w, r) {
		return
	}
	id := r.PathValue("id")
	live, ok := s.Hub.Live(id)
	if !ok {
		s.refuseStoredCancel(w, id)
		return
	}
	outcome, err := live.requestCancel()
	switch {
	case err != nil:
		writeCancelFailure(w, id, err)
	case outcome.Status == runtime.CancelRunEnded:
		writeLiveFinished(r.Context(), w, live)
	default:
		accepted := cancelAccepted{RunID: id, Reason: string(outcome.Reason), AlreadyRequested: outcome.Status == runtime.CancelAlreadyRequested}
		writeJSON(w, http.StatusAccepted, map[string]any{"cancel": accepted})
	}
}

// readEmptyBody accepts only a request without a body: the client chooses
// nothing about a cancel (ADR-0079 decision 1).
func readEmptyBody(w http.ResponseWriter, r *http.Request) bool {
	n, err := io.Copy(io.Discard, io.LimitReader(r.Body, 1))
	if err != nil || n > 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "this route takes no request body")
		return false
	}
	return true
}

// refuseStoredCancel answers for a run this server does not execute: unknown
// or unreadable as GET /runs/{id}, finished as recorded, otherwise not active.
func (s *Server) refuseStoredCancel(w http.ResponseWriter, id string) {
	rec, err := s.Store.Read(id)
	if err != nil {
		writeReadFailure(w, err)
		return
	}
	if finished, ok := runFinishedOf(rec.Events); ok {
		writeRunFinished(w, id, finished)
		return
	}
	writeJSON(w, http.StatusConflict, map[string]any{
		"error": map[string]string{"code": codeRunNotActive, "message": "this run is not executed by this server"},
		"run":   inactiveRun{ID: id, Status: rec.Summary.Status},
	})
}

func writeCancelFailure(w http.ResponseWriter, id string, err error) {
	switch {
	case errors.Is(err, runtime.ErrCancelNotRecorded):
		writeError(w, http.StatusInternalServerError, codeCancelNotRecorded, "the cancel request could not be recorded; the run was not cancelled by it")
	case errors.Is(err, runtime.ErrRunNotAttached):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": map[string]string{"code": codeRunNotActive, "message": "this run cannot be cancelled by this server"},
			"run":   inactiveRun{ID: id, Status: "running"},
		})
	default:
		writeError(w, http.StatusInternalServerError, "internal", "could not cancel the run")
	}
}

// writeLiveFinished answers a cancel that arrived after the runtime decided the
// run's end: it waits for that run_finished to reach the hub, which follows at
// once, and reports it. A run whose end could not be stored recorded nothing,
// and a withdrawn resume never ran.
func writeLiveFinished(ctx context.Context, w http.ResponseWriter, live *LiveRun) {
	finished, ok := awaitRunFinished(ctx, live)
	switch {
	case ok:
		writeRunFinished(w, live.id, finished)
	case live.Err() != "":
		writeError(w, http.StatusInternalServerError, codeCancelNotRecorded, "the run stopped because it could not be stored")
	default:
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": map[string]string{"code": codeRunNotActive, "message": "this run is not executed by this server"},
			"run":   inactiveRun{ID: live.id, Status: "interrupted"},
		})
	}
}

func writeRunFinished(w http.ResponseWriter, id string, finished events.RunFinishedPayload) {
	writeJSON(w, http.StatusConflict, map[string]any{
		"error": map[string]string{"code": codeRunFinished, "message": "the run has already finished"},
		"run":   finishedRun{ID: id, Status: finished.Status, Reason: finished.Reason},
	})
}

// awaitRunFinished follows the live run until it is done and returns its
// run_finished; false when it stopped without one or ctx ended first.
func awaitRunFinished(ctx context.Context, live *LiveRun) (events.RunFinishedPayload, bool) {
	next := 0
	for {
		batch, done, changed := live.From(next)
		next += len(batch)
		if finished, ok := runFinishedOf(batch); ok {
			return finished, true
		}
		if done {
			return events.RunFinishedPayload{}, false
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return events.RunFinishedPayload{}, false
		}
	}
}

// runFinishedOf returns the payload of the run_finished in evs.
func runFinishedOf(evs []events.Event) (events.RunFinishedPayload, bool) {
	for i := len(evs) - 1; i >= 0; i-- {
		if p, ok := evs[i].Payload.(events.RunFinishedPayload); ok && evs[i].Type == events.RunFinished {
			return p, true
		}
	}
	return events.RunFinishedPayload{}, false
}

// requestCancel asks the run's handle to cancel. A run whose log failed records
// nothing; a run whose run_finished the hub already holds has ended.
func (r *LiveRun) requestCancel() (runtime.CancelOutcome, error) {
	r.mu.Lock()
	failed, done, handle := r.err != "", r.done, r.cancel
	r.mu.Unlock()
	switch {
	case failed:
		return runtime.CancelOutcome{}, runtime.ErrCancelNotRecorded
	case done:
		return runtime.CancelOutcome{Status: runtime.CancelRunEnded}, nil
	}
	return handle.RequestUserCancel()
}
