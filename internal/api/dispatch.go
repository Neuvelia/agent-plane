package api

import (
	"context"
	"errors"
	"net/http"
	"sync"
)

// How a run is executed in the background for a request that starts or resumes
// it: the latch that decides whether it began, and the answer.

// startGate decides once whether a start is abandoned by its client or has
// begun. Whichever comes first wins, so a run that began is never cancelled by
// the request that started it, and an abandoned start never begins.
type startGate struct {
	mu               sync.Mutex
	begun, abandoned bool
	cancel           context.CancelFunc
}

type startGateKey struct{}

func (g *startGate) abandon() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.begun {
		g.abandoned = true
		g.cancel()
	}
}

func (g *startGate) begin() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.abandoned {
		return context.Canceled
	}
	g.begun = true
	return nil
}

// BeginRun marks the start as begun: a StartFunc calls it right before it
// creates the run. It returns context.Canceled when the client already left,
// in which case the StartFunc must create nothing. A context that did not come
// from POST /runs has no gate and always begins.
func BeginRun(ctx context.Context) error {
	if g, ok := ctx.Value(startGateKey{}).(*startGate); ok {
		return g.begin()
	}
	return nil
}

// backgroundRun is a run that dispatch executes: work runs it, and accepted is
// the 202 body once its first event is durable.
type backgroundRun struct {
	slot     *Slot
	work     func(context.Context) error
	accepted func() any
}

// admit counts one unit of work in wg unless shutdown began; Serve waits for
// what was counted.
func (s *Server) admit(wg *sync.WaitGroup) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.draining {
		return false
	}
	wg.Add(1)
	return true
}

// dispatch runs a run in the background and answers when its first event is
// durable, or when it ended without one.
func (s *Server) dispatch(w http.ResponseWriter, r *http.Request, run backgroundRun) {
	slot := run.slot
	failed := make(chan error, 1)
	if !s.admit(&s.active) {
		writeError(w, http.StatusServiceUnavailable, codeShuttingDown, "the server is shutting down")
		return
	}
	// A client that leaves before the run began abandons it: the checks that
	// still run see a cancelled context and nothing is appended. The work calls
	// BeginRun right before it writes the run; from then on the run outlives
	// the request, and the latch decides that exactly once.
	baseCtx, release := context.WithCancel(s.baseCtx)
	gate := &startGate{cancel: release}
	startCtx := context.WithValue(baseCtx, startGateKey{}, gate)
	go func() {
		defer s.active.Done()
		defer release()
		err := run.work(startCtx)
		var storage *StorageError
		var stopped *StoppedError
		switch {
		case errors.As(err, &storage):
			slot.Fail(err) // a started run that could not be stored is stopped and flagged
		case errors.As(err, &stopped):
			slot.Stop(stopped.Message)
		}
		slot.discard() // does nothing once an event was appended
		slot.close()
		failed <- err
	}()
	select {
	case <-slot.Started:
		writeJSON(w, http.StatusAccepted, run.accepted())
	case err := <-failed:
		select {
		case <-slot.Started: // the run began and already finished; it is listed normally
			writeJSON(w, http.StatusAccepted, run.accepted())
		default:
			if s.refuseStopped(w) { // a check that the stop cancelled can look like a refusal
				return
			}
			writeNotStarted(w, err)
		}
	case <-r.Context().Done():
		gate.abandon()
	}
}

// writeNotStarted answers for a run that ended without an event.
func writeNotStarted(w http.ResponseWriter, err error) {
	var se *StartError
	switch {
	case errors.As(err, &se):
		writeJSON(w, se.Status, refusalBody(se))
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal", "run failed to start")
	default:
		writeError(w, http.StatusInternalServerError, "internal", "run ended without events")
	}
}
