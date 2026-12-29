package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// roadmap: F2.14-AC9
func TestStartRefusalCarriesItsCodeAndNodeIDsAndNothingElse(t *testing.T) {
	start := func(context.Context, StartRequest, func(events.Event) error, runtime.DecisionProvider) error {
		return &StartError{Status: http.StatusUnprocessableEntity, Code: "workspace_not_registered", Message: "fixed text", Nodes: []string{"a", "b"}}
	}
	_, ts := newServer(t, start)
	resp, body := do(t, ts, "POST", "/runs", `{"graph_path":"/g.yaml"}`, true)
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("status %d %s", resp.StatusCode, body)
	}
	want := `{"error":{"code":"workspace_not_registered","message":"fixed text"},"nodes":["a","b"]}`
	if strings.TrimSpace(body) != want {
		t.Fatalf("body %s", body)
	}
	var plain errorBody
	start = func(context.Context, StartRequest, func(events.Event) error, runtime.DecisionProvider) error {
		return &StartError{Status: http.StatusUnprocessableEntity, Message: "graph is invalid"}
	}
	_, ts = newServer(t, start)
	_, body = do(t, ts, "POST", "/runs", `{"graph_path":"/g.yaml"}`, true)
	if err := json.Unmarshal([]byte(body), &plain); err != nil || plain.Error.Code != "cannot_start" || plain.Nodes != nil {
		t.Fatalf("plain refusal %s", body)
	}
}

// roadmap: F2.14-AC9
func TestRequestCancelledBeforeTheRunBeganCancelsTheStartContext(t *testing.T) {
	entered := make(chan struct{})
	cancelled := make(chan error, 1)
	start := func(ctx context.Context, _ StartRequest, _ func(events.Event) error, _ runtime.DecisionProvider) error {
		close(entered)
		select {
		case <-ctx.Done():
			cancelled <- ctx.Err()
		case <-time.After(10 * time.Second):
			cancelled <- nil
		}
		return ctx.Err()
	}
	_, ts := newServer(t, start)
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, "POST", ts.URL+"/runs", strings.NewReader(`{"graph_path":"/g.yaml"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	<-entered
	cancel()
	<-done
	if err := <-cancelled; !errors.Is(err, context.Canceled) {
		t.Fatalf("start context error %v", err)
	}
}

// roadmap: F2.14-AC9
func TestRegisteredRepositoriesIsASnapshotOfTheSet(t *testing.T) {
	s := &Server{}
	if got := s.RegisteredRepositories(); len(got) != 0 {
		t.Fatalf("fresh server holds %v", got)
	}
	s.repos.roots = map[string]string{"/r": "g"}
	snapshot := s.RegisteredRepositories()
	delete(s.repos.roots, "/r")
	if _, ok := snapshot["/r"]; !ok || len(s.RegisteredRepositories()) != 0 {
		t.Fatalf("snapshot %v", snapshot)
	}
}

// roadmap: F2.14-AC9
func TestBeginRunAndAbandonDecideOnce(t *testing.T) {
	if err := BeginRun(context.Background()); err != nil {
		t.Fatalf("a context without a gate must begin: %v", err)
	}
	for _, abandonFirst := range []bool{true, false} {
		ctx, cancel := context.WithCancel(context.Background())
		g := &startGate{cancel: cancel}
		gated := context.WithValue(ctx, startGateKey{}, g)
		var err error
		if abandonFirst {
			g.abandon()
			err = BeginRun(gated)
		} else {
			err = BeginRun(gated)
			g.abandon()
		}
		if abandonFirst != errors.Is(err, context.Canceled) || abandonFirst != (ctx.Err() != nil) {
			t.Fatalf("abandonFirst=%v: begin error %v, context error %v", abandonFirst, err, ctx.Err())
		}
		cancel()
	}
}
