package api

import (
	"context"
	"net/http"
	"time"

	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// Work that starts processes (Git, probes) for a request, and how a stopping
// server ends it, so that none of those processes outlives it (F3.4). The bounds
// count from the start of the stop and do not depend on --cancel-grace.
const (
	// ownedKillAfter is how long such a process has to end on its own before it
	// is killed.
	ownedKillAfter = 3 * time.Second
	// ownedKillWait is how long Serve then waits for the work to see it gone.
	ownedKillWait = 2 * time.Second
)

// owning wraps a route whose handler starts processes. Server stop cancels such
// a request at once, and Serve waits for it.
func (s *Server) owning(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.admit(&s.owned) {
			writeError(w, http.StatusServiceUnavailable, codeShuttingDown, "the server is shutting down")
			return
		}
		defer s.owned.Done()
		ctx, cancel := context.WithCancel(s.OwnedContext(r.Context()))
		defer cancel()
		defer context.AfterFunc(s.baseCtx, cancel)()
		next(w, r.WithContext(ctx))
	}
}

// refuseStopped answers 503 when the server is stopping, and reports that it
// did. A route calls it after its probes: a probe that the stop cancelled must
// not be read as a fact.
func (s *Server) refuseStopped(w http.ResponseWriter) bool {
	if s.baseCtx.Err() == nil {
		return false
	}
	writeError(w, http.StatusServiceUnavailable, codeShuttingDown, "the server is shutting down")
	return true
}

func (s *Server) kill() <-chan struct{} {
	if s == nil {
		return nil
	}
	return s.killOwned
}

// OwnedContext returns ctx for checks made on behalf of a request: a stopping
// server kills their processes within the bound of requests, not of runs. A nil
// Server leaves ctx without one.
func (s *Server) OwnedContext(ctx context.Context) context.Context {
	return proctree.WithEscalation(ctx, s.kill())
}

// OwnWork counts work of a run start that owns processes, which Serve then waits
// for within the bound of requests, and returns its context. Call done when it
// ended. Work begun after the stop has seen the runs end is refused. A nil
// Server counts nothing.
func (s *Server) OwnWork(ctx context.Context) (owned context.Context, done func(), ok bool) {
	if s == nil {
		return ctx, func() {}, true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ownedClosed {
		return ctx, func() {}, false
	}
	s.owned.Add(1)
	return s.OwnedContext(ctx), s.owned.Done, true
}

// OwnChecks runs checks as work of a run start (OwnWork).
func (s *Server) OwnChecks(ctx context.Context, checks func(context.Context) error) error {
	owned, done, ok := s.OwnWork(ctx)
	if !ok {
		return context.Canceled
	}
	defer done()
	return checks(owned)
}

// OwnMetadata makes Serve wait for a run's metadata provider, which the runtime
// abandons once its context ends.
func (s *Server) OwnMetadata(provider func(context.Context) runtime.RunMetadata) func(context.Context) runtime.RunMetadata {
	return func(ctx context.Context) runtime.RunMetadata {
		owned, done, ok := s.OwnWork(ctx)
		if !ok {
			return runtime.RunMetadata{}
		}
		defer done()
		return provider(owned)
	}
}

// stopRequests admits nothing new and waits for the work that owns processes;
// runs closes once the runs ended or were given up. What is left after
// ownedKillAfter, or at once on a second interrupt, is killed. The returned
// channel closes at the latest ownedKillWait after that.
func (s *Server) stopRequests(runs <-chan struct{}) <-chan struct{} {
	s.mu.Lock()
	s.draining = true
	s.mu.Unlock()
	after, wait := ownedKillAfter, ownedKillWait
	if s.ownedKillAfter > 0 {
		after, wait = s.ownedKillAfter, s.ownedKillWait
	}
	grace := time.After(after)
	owned := waited(func() { s.waitOwned(runs) })
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-owned:
			return
		case <-grace:
		case <-s.Escalate:
		}
		close(s.killOwned)
		select {
		case <-owned:
		case <-time.After(wait):
		}
	}()
	return done
}

// drainRuns gives the runs, which were cancelled with the server, a bounded
// moment to record their terminal event so a stopped server leaves no
// half-written run.
func (s *Server) drainRuns() {
	select {
	case <-waited(s.active.Wait):
	case <-time.After(s.drainBound()):
	}
}

// waitOwned returns once no work that owns processes is left: admitted
// requests, the work of run starts (OwnWork), and the capability detection, which
// outlives its request. Only runs add to it during a stop, so they come first.
func (s *Server) waitOwned(runs <-chan struct{}) {
	<-runs
	s.mu.Lock()
	s.ownedClosed = true
	s.mu.Unlock()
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
