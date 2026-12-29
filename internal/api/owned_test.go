package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/capability"
	"github.com/Neuvelia/tarmind/internal/proctree"
)

// serving starts s.Serve on a loopback listener and returns how to call and
// stop it.
func serving(t *testing.T, s *Server) (addr string, stop context.CancelFunc, returned <-chan error) {
	t.Helper()
	l, err := Listen()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, l) }()
	return l.Addr().String(), cancel, done
}

func ask(addr, method, path, body string) {
	req, err := http.NewRequest(method, "http://"+addr+path, strings.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if resp, err := http.DefaultClient.Do(req); err == nil {
		_ = resp.Body.Close()
	}
}

func await(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatal("never happened: " + what)
	}
}

// A request that owns processes is cancelled by the stop; one that has not
// ended within the drain bound is told to kill them, and Serve waits for it.
func TestServeStopCancelsAndThenKillsForAProcessOwningRequest(t *testing.T) {
	entered, cancelled, ended := make(chan struct{}), make(chan struct{}), make(chan struct{})
	s := &Server{Token: token, DrainBound: 10 * time.Millisecond, ValidateRepository: func(ctx context.Context, _ string) (string, error) {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		<-proctree.EscalationFrom(ctx)
		close(ended)
		return "", ctx.Err()
	}}
	addr, stop, returned := serving(t, s)
	go ask(addr, "POST", "/repositories/grants", `{"path":"/repo"}`)
	await(t, entered, "the request")
	stop()
	await(t, cancelled, "the request was cancelled")
	select {
	case <-returned:
	case <-time.After(10 * time.Second):
		t.Fatal("Serve did not return")
	}
	select {
	case <-ended:
	default:
		t.Fatal("Serve returned before the request had ended")
	}
}

// A capability detection outlives its request, so Serve waits for it as well.
func TestServeStopWaitsForTheCapabilityDetection(t *testing.T) {
	entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	s := &Server{Token: token, Capabilities: &capability.Service{Detect: func(ctx context.Context) capability.Report {
		close(entered)
		<-ctx.Done()
		<-release
		close(finished)
		return capability.Report{}
	}}}
	addr, stop, returned := serving(t, s)
	go ask(addr, "POST", "/capabilities/check", "")
	await(t, entered, "the detection")
	stop()
	select {
	case <-returned:
		t.Fatal("Serve returned while the detection ran")
	case <-time.After(500 * time.Millisecond): // the request itself ends at once
	}
	close(release)
	select {
	case <-returned:
	case <-time.After(10 * time.Second):
		t.Fatal("Serve did not return")
	}
	await(t, finished, "the detection ended")
}
