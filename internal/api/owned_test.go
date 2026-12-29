package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/capability"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/store"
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

// ask sends a request and returns its status and body; status 0 means that the
// server closed the connection without an answer.
func ask(addr, method, path, body string) <-chan answered {
	got := make(chan answered, 1)
	go func() {
		req, err := http.NewRequest(method, "http://"+addr+path, strings.NewReader(body))
		if err != nil {
			got <- answered{}
			return
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			got <- answered{}
			return
		}
		defer func() { _ = resp.Body.Close() }()
		text, _ := io.ReadAll(resp.Body)
		got <- answered{resp.StatusCode, string(text)}
	}()
	return got
}

type answered struct {
	status int
	body   string
}

func await[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatal("never happened: " + what)
		var zero T
		return zero
	}
}

const grantRepository = `{"path":"/repo"}`

// The stop cancels a request at once: it still has its connection to answer on,
// which the HTTP shutdown closes 2 s later. The cancelled check is not reported
// as a fact about the folder.
func TestServeStopCancelsARequestAtOnceAndAnswersShuttingDown(t *testing.T) {
	entered := make(chan struct{})
	s := &Server{Token: token, ValidateRepository: func(ctx context.Context, _ string) (string, error) {
		close(entered)
		<-ctx.Done()
		return "", ctx.Err()
	}}
	addr, stop, returned := serving(t, s)
	got := ask(addr, "POST", "/repositories/grants", grantRepository)
	await(t, entered, "the request")
	stop()
	answer := await(t, got, "an answer")
	if answer.status != http.StatusServiceUnavailable || !strings.Contains(answer.body, codeShuttingDown) {
		t.Fatalf("answer %d %q, want 503 %s", answer.status, answer.body, codeShuttingDown)
	}
	await(t, returned, "Serve returned")
}

// stubborn is a repository check that ends only when told to kill, and then
// reports on ended.
func stubborn(entered, ended chan struct{}) RepositoryValidator {
	return func(ctx context.Context, _ string) (string, error) {
		close(entered)
		<-proctree.EscalationFrom(ctx)
		close(ended)
		return "", ctx.Err()
	}
}

// The kill comes within the bound of requests, however long runs may drain, and
// counted from the start of the stop: its answer beats the HTTP shutdown.
func TestServeStopKillsAfterItsOwnBound(t *testing.T) {
	entered, ended := make(chan struct{}), make(chan struct{})
	s := &Server{Token: token, DrainBound: time.Hour, ownedKillAfter: 10 * time.Millisecond, ownedKillWait: time.Minute, ValidateRepository: stubborn(entered, ended)}
	addr, stop, returned := serving(t, s)
	got := ask(addr, "POST", "/repositories/grants", grantRepository)
	await(t, entered, "the request")
	stop()
	if answer := await(t, got, "an answer"); answer.status != http.StatusServiceUnavailable {
		t.Fatalf("answer %d %q", answer.status, answer.body)
	}
	await(t, returned, "Serve returned")
	select {
	case <-ended:
	default:
		t.Fatal("Serve returned before the request had ended")
	}
}

func TestServeStopKillsAtOnceOnASecondInterrupt(t *testing.T) {
	entered, ended := make(chan struct{}), make(chan struct{})
	escalate := make(chan struct{})
	s := &Server{Token: token, Escalate: escalate, ownedKillAfter: time.Hour, ownedKillWait: time.Minute, ValidateRepository: stubborn(entered, ended)}
	addr, stop, returned := serving(t, s)
	ask(addr, "POST", "/repositories/grants", grantRepository)
	await(t, entered, "the request")
	stop()
	close(escalate)
	await(t, returned, "Serve returned")
	await(t, ended, "the request was told to kill")
}

// Serve gives up on work that outlasts even the kill.
func TestServeStopGivesUpAfterTheKillWait(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(release) })
	s := &Server{Token: token, DrainBound: time.Hour, ownedKillAfter: 10 * time.Millisecond, ownedKillWait: 10 * time.Millisecond, ValidateRepository: func(context.Context, string) (string, error) {
		close(entered)
		<-release
		return "", nil
	}}
	addr, stop, returned := serving(t, s)
	ask(addr, "POST", "/repositories/grants", grantRepository)
	await(t, entered, "the request")
	stop()
	await(t, returned, "Serve returned")
}

// D1 of #555: 5 s in total.
func TestStopBoundOfRequestsIsFiveSeconds(t *testing.T) {
	if ownedKillAfter != 3*time.Second || ownedKillAfter+ownedKillWait != 5*time.Second {
		t.Fatalf("kill after %s, wait %s", ownedKillAfter, ownedKillWait)
	}
}

// A provider that the runtime abandoned is waited for; one first called after
// the runs ended never starts.
func TestOwnedMetadataIsWaitedForAndNotStartedLate(t *testing.T) {
	entered, finish := make(chan struct{}), make(chan struct{})
	calls := 0
	s := &Server{}
	owned := s.OwnMetadata(func(context.Context) runtime.RunMetadata {
		calls++
		close(entered)
		<-finish
		return runtime.RunMetadata{}
	})
	go owned(context.Background())
	await(t, entered, "the provider")
	runs := make(chan struct{})
	close(runs)
	done := waited(func() { s.waitOwned(runs) })
	select {
	case <-done:
		t.Fatal("not waited for")
	case <-time.After(20 * time.Millisecond):
	}
	close(finish)
	await(t, done, "the provider ended")
	owned(context.Background())
	if calls != 1 {
		t.Fatalf("the provider ran %d times", calls)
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
	ask(addr, "POST", "/capabilities/check", "")
	await(t, entered, "the detection")
	stop()
	select {
	case <-returned:
		t.Fatal("Serve returned while the detection ran")
	case <-time.After(500 * time.Millisecond): // the request itself ends at once
	}
	close(release)
	await(t, returned, "Serve returned")
	await(t, finished, "the detection ended")
}

// A start and a resume that the stop cancelled before their first event answer
// as cancelled, whatever their checks made of it.
func TestServeStopAnswersShuttingDownForARunThatDidNotStart(t *testing.T) {
	for name, failure := range map[string]error{
		"refusal": &StartError{Status: http.StatusUnprocessableEntity, Message: "cwd is not inside a non-bare Git worktree"},
		"failure": context.Canceled,
	} {
		for _, path := range []string{"/runs", "/runs/" + runID + "/resume"} {
			t.Run(name+" "+path, func(t *testing.T) {
				entered := make(chan struct{})
				work := func(ctx context.Context) error {
					close(entered)
					<-ctx.Done()
					return failure
				}
				s := &Server{Token: token, Store: store.Store{Dir: t.TempDir()}, Hub: NewHub()}
				s.Start = func(ctx context.Context, _ StartRequest, _ func(events.Event) error, _ runtime.DecisionProvider) error {
					return work(ctx)
				}
				s.Resume = func(ctx context.Context, _ ResumeRequest, _ *ResumedRun, _ runtime.DecisionProvider) error {
					return work(ctx)
				}
				body := `{}`
				if path == "/runs" {
					body = `{"graph_path":"/g.yaml"}`
				}
				addr, stop, returned := serving(t, s)
				got := ask(addr, "POST", path, body)
				await(t, entered, "the request")
				stop()
				answer := await(t, got, "an answer")
				if answer.status != http.StatusServiceUnavailable || !strings.Contains(answer.body, codeShuttingDown) {
					t.Fatalf("answer %d %q, want 503 %s", answer.status, answer.body, codeShuttingDown)
				}
				await(t, returned, "Serve returned")
			})
		}
	}
}

// Checks of a run start end before Serve returns, and none begins afterwards.
func TestOwnedChecksAreNotStartedLate(t *testing.T) {
	s := &Server{}
	runs := make(chan struct{})
	close(runs)
	s.waitOwned(runs)
	err := s.OwnChecks(context.Background(), func(context.Context) error {
		t.Error("the checks ran after the stop gave up on runs")
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
}

// The checks of a run start are waited for within the bound of requests also
// when the runs are given up earlier (a tiny --cancel-grace).
func TestServeStopWaitsForTheChecksOfARunStartBeyondTheDrainBound(t *testing.T) {
	entered, ended := make(chan struct{}), make(chan struct{})
	s := &Server{Token: token, Hub: NewHub(), DrainBound: time.Millisecond, ownedKillAfter: 200 * time.Millisecond, ownedKillWait: time.Minute}
	addr, stop, returned := serving(t, s)
	await(t, ask(addr, "GET", "/approvals", ""), "Serve is up")
	go func() {
		_ = s.OwnChecks(context.Background(), func(owned context.Context) error {
			_, err := stubborn(entered, ended)(owned, "")
			return err
		})
	}()
	await(t, entered, "the checks")
	s.active.Add(1) // a run that never ends: only the drain bound ends that wait
	defer s.active.Done()
	stop()
	await(t, returned, "Serve returned")
	select {
	case <-ended:
	default:
		t.Fatal("Serve returned before the checks had ended")
	}
}
