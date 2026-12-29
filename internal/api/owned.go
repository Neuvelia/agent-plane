package api

import (
	"context"
	"net/http"
	"time"

	"github.com/Neuvelia/tarmind/internal/proctree"
)

// Requests that start processes (Git, probes) and how a stopping server ends
// them, so that none of their processes outlives it (F3.4).

// killWait is how long Serve waits, after it told the processes of requests to
// be killed, for those requests to see them gone.
const killWait = 2 * time.Second

// owning wraps a route whose handler starts processes. Server stop cancels such
// a request at once, and Serve waits for it.
func (s *Server) owning(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.admit(&s.owned) {
			writeError(w, http.StatusServiceUnavailable, codeShuttingDown, "the server is shutting down")
			return
		}
		defer s.owned.Done()
		ctx, cancel := context.WithCancel(proctree.WithEscalation(r.Context(), s.killOwned))
		defer cancel()
		defer context.AfterFunc(s.baseCtx, cancel)()
		next(w, r.WithContext(ctx))
	}
}

// drain admits nothing new and waits, within the drain bound, for the runs and
// the process-owning requests that the stop cancelled. Processes a request
// still has then are killed without the rest of their grace.
func (s *Server) drain() {
	s.mu.Lock()
	s.draining = true
	s.mu.Unlock()
	bound, cancel := context.WithTimeout(context.Background(), s.drainBound())
	defer cancel()
	requests := waited(s.waitOwned)
	// Runs were cancelled with the server; give them a bounded moment to record
	// their terminal event so a stopped server leaves no half-written run.
	select {
	case <-waited(s.active.Wait):
	case <-bound.Done():
	}
	select {
	case <-requests:
		return
	case <-bound.Done():
	}
	close(s.killOwned)
	select {
	case <-requests:
	case <-time.After(killWait):
	}
}

// waitOwned returns once no process-owning request is left, nor the capability
// detection one of them started, which outlives its request.
func (s *Server) waitOwned() {
	s.owned.Wait()
	if s.Capabilities != nil {
		s.Capabilities.Wait()
	}
}

// waited closes the returned channel when wait returns.
func waited(wait func()) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		wait()
	}()
	return done
}
