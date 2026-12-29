package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// startRecorder is a StartFunc that records the request it was given and then
// refuses, so no run is ever created.
type startRecorder struct {
	calls   int
	request StartRequest
}

func (r *startRecorder) start(_ context.Context, request StartRequest, _ func(events.Event) error, _ runtime.DecisionProvider) error {
	r.calls++
	r.request = request
	return &StartError{Status: http.StatusUnprocessableEntity, Message: "recorded"}
}

func concurrencyServer(t *testing.T, limit int) (*Server, *startRecorder, func(body string) (int, errorBody)) {
	t.Helper()
	recorder := &startRecorder{}
	s, ts := newServer(t, recorder.start)
	s.MaxConcurrency = limit
	post := func(body string) (int, errorBody) {
		resp, text := do(t, ts, "POST", "/runs", body, true)
		var refusal errorBody
		if err := json.Unmarshal([]byte(text), &refusal); err != nil {
			t.Fatalf("body %q: %v", text, err)
		}
		return resp.StatusCode, refusal
	}
	return s, recorder, post
}

// #209 slice B, ADR-0064 decision 2: a valid value, or none, reaches the
// StartFunc as StartRequest.MaxConcurrency (zero for the default).
func TestStartPassesTheRequestedMaxConcurrency(t *testing.T) {
	for body, want := range map[string]int{
		`{"graph_path":"/g.yaml"}`:                        0,
		`{"graph_path":"/g.yaml","max_concurrency":null}`: 0,
		`{"graph_path":"/g.yaml","max_concurrency":1}`:    1,
		`{"graph_path":"/g.yaml","max_concurrency":3}`:    3,
	} {
		_, recorder, post := concurrencyServer(t, 3)
		if status, _ := post(body); status != http.StatusUnprocessableEntity || recorder.calls != 1 {
			t.Fatalf("%s: status %d, start called %d times", body, status, recorder.calls)
		}
		got := recorder.request
		if got.MaxConcurrency != want || got.GraphPath != "/g.yaml" {
			t.Fatalf("%s: StartRequest = %+v, want MaxConcurrency %d", body, got, want)
		}
	}
}

// #209 slice B, ADR-0064 decision 2: a refused value never reaches the
// StartFunc and no run exists afterwards.
func TestStartRefusesAnInvalidMaxConcurrencyBeforeStarting(t *testing.T) {
	cases := []struct {
		value, code, message string
		status               int
	}{
		{"4", "max_concurrency_above_limit", "max_concurrency must be at most 3 (serve --max-concurrency)", http.StatusUnprocessableEntity},
		{"0", "bad_request", "max_concurrency must be at least 1", http.StatusBadRequest},
		{"-1", "bad_request", "max_concurrency must be at least 1", http.StatusBadRequest},
		{`"2"`, "bad_request", "max_concurrency must be an integer", http.StatusBadRequest},
		{"2.5", "bad_request", "max_concurrency must be an integer", http.StatusBadRequest},
		{"2.0", "bad_request", "max_concurrency must be an integer", http.StatusBadRequest},
		{"true", "bad_request", "max_concurrency must be an integer", http.StatusBadRequest},
		{"{}", "bad_request", "max_concurrency must be an integer", http.StatusBadRequest},
		{"[1]", "bad_request", "max_concurrency must be an integer", http.StatusBadRequest},
		{"1e3", "bad_request", "max_concurrency must be an integer", http.StatusBadRequest},
		{"-0", "bad_request", "max_concurrency must be at least 1", http.StatusBadRequest},
		{"99999999999999999999", "max_concurrency_above_limit", "max_concurrency must be at most 3 (serve --max-concurrency)", http.StatusUnprocessableEntity},
		{"-99999999999999999999", "bad_request", "max_concurrency must be at least 1", http.StatusBadRequest},
	}
	for _, c := range cases {
		s, recorder, post := concurrencyServer(t, 3)
		status, refusal := post(`{"graph_path":"/g.yaml","max_concurrency":` + c.value + `}`)
		if status != c.status || refusal.Error.Code != c.code || refusal.Error.Message != c.message {
			t.Fatalf("max_concurrency %s: %d %+v, want %d %s %q", c.value, status, refusal.Error, c.status, c.code, c.message)
		}
		if recorder.calls != 0 {
			t.Fatalf("max_concurrency %s reached the StartFunc", c.value)
		}
		if runs, err := s.Store.List(); err != nil || len(runs) != 0 {
			t.Fatalf("max_concurrency %s left runs %v (%v)", c.value, runs, err)
		}
	}
}

// #209 slice B, ADR-0064 decision 2: the graph fields are checked first, then
// max_concurrency, then the grant lookup.
func TestStartChecksMaxConcurrencyBetweenTheGraphFieldsAndTheGrant(t *testing.T) {
	_, recorder, post := concurrencyServer(t, 2)
	_, refusal := post(`{"max_concurrency":"x"}`)
	if refusal.Error.Message != "exactly one of graph_path and graph_grant is required" {
		t.Fatalf("missing graph: %+v", refusal.Error)
	}
	status, refusal := post(`{"graph_grant":"no-such-grant","max_concurrency":9}`)
	if status != http.StatusUnprocessableEntity || refusal.Error.Code != "max_concurrency_above_limit" {
		t.Fatalf("unknown grant with a bad value: %d %+v, want the max_concurrency refusal", status, refusal.Error)
	}
	if recorder.calls != 0 {
		t.Fatal("a refused request reached the StartFunc")
	}
}
