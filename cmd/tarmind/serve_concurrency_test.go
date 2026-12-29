package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// recordedConcurrency reads run_started.max_concurrency from one run's event
// stream, which ends when the run has finished.
func recordedConcurrency(t *testing.T, s *servedAPI, runID string) int {
	t.Helper()
	_, stream := s.call(t, "GET", "/runs/"+runID+"/events", "")
	for _, line := range strings.Split(stream, "\n") {
		if !strings.HasPrefix(line, `data: {"`) {
			continue
		}
		var e events.Event
		if err := json.Unmarshal([]byte(line[6:]), &e); err != nil {
			t.Fatal(err)
		}
		if p, ok := e.Payload.(events.RunStartedPayload); ok {
			return p.MaxConcurrency
		}
	}
	t.Fatalf("no run_started in the stream of %s", runID)
	return 0
}

// #209 slice B, ADR-0064: a served run records the lower per-run value it
// asked for, or the --max-concurrency flag without one; a higher value is
// refused with 422 and starts nothing.
func TestServeRecordsThePerRunMaxConcurrency(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the graph uses POSIX printf")
	}
	s := startServe(t, "--max-concurrency", "3")
	graphPath, _ := filepath.Abs(filepath.Join("testdata", "golden", "chain.yaml"))
	for body, want := range map[string]int{
		`{"graph_path":` + quote(graphPath) + `,"max_concurrency":1}`: 1,
		`{"graph_path":` + quote(graphPath) + `}`:                     3,
	} {
		code, answer := s.call(t, "POST", "/runs", body)
		var started struct {
			RunID string `json:"run_id"`
		}
		if err := json.Unmarshal([]byte(answer), &started); code != http.StatusAccepted || err != nil {
			t.Fatalf("%s: %d %s", body, code, answer)
		}
		if got := recordedConcurrency(t, s, started.RunID); got != want {
			t.Fatalf("%s: run_started.max_concurrency = %d, want %d", body, got, want)
		}
	}
	code, answer := s.call(t, "POST", "/runs", `{"graph_path":`+quote(graphPath)+`,"max_concurrency":4}`)
	if code != http.StatusUnprocessableEntity || !strings.Contains(answer, `"max_concurrency_above_limit"`) || !strings.Contains(answer, "at most 3") {
		t.Fatalf("above the flag: %d %s", code, answer)
	}
	if _, list := s.call(t, "GET", "/runs", ""); strings.Count(list, `"run_id"`) != 2 {
		t.Fatalf("a refused start must create no run: %s", list)
	}
}

// #209 slice B, ADR-0064 decision 4: `run` records its --max-concurrency.
func TestRunRecordsItsMaxConcurrencyFlag(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the graph uses POSIX printf")
	}
	code, out, errout := cli(t, "run", filepath.Join("testdata", "golden", "chain.yaml"), "--json", "--max-concurrency", "1")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errout)
	}
	if !regexp.MustCompile(`"type":"run_started"[^\n]*?"max_concurrency":1}`).MatchString(out) {
		t.Fatalf("run_started does not record --max-concurrency 1: %s", out)
	}
}
