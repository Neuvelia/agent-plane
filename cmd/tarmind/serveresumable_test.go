package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/api"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// F3.3a: what GET /runs/{id} says about resuming an interrupted run.

// roadmap: F3.3a-AC1
func TestRunDetailSaysWhetherAResumeCanBeAttempted(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "resume runs on Linux and macOS")
	s, _, id := cutRun(t)
	served := serveStore(t, s)
	requireRunBody(t, served, id, `"resume":{"available":true}`)

	manifest := filepath.Join(s.Dir, id, "resume.json")
	if err := os.WriteFile(manifest, []byte(`{"format_version":999}`), 0o600); err != nil {
		t.Fatal(err)
	}
	requireRunBody(t, served, id, `"resume":{"available":false,"reason":"unreadable"}`)

	if err := os.Remove(manifest); err != nil {
		t.Fatal(err)
	}
	requireRunBody(t, served, id, `"resume":{"available":false,"reason":"not_resumable"}`)

	if got := resumeAvailability(s, windowsGOOS, id); got != (api.ResumeAvailability{Reason: api.ResumeUnsupportedPlatform}) {
		t.Fatalf("on Windows: %+v", got)
	}
}

// roadmap: F3.3a-AC1
func TestRunDetailOffersNoResumeForAFinishedRun(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "resume runs on Linux and macOS")
	s, _, id := cutRun(t)
	served := serveStore(t, s)
	if answer := postResume(t, served, id, `{"retry":["b"]}`); answer.status != http.StatusAccepted {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
	requireStream(t, served, s, id) // returns once the run has ended
	status, body := served.call(t, "GET", "/runs/"+id, "")
	if status != http.StatusOK || strings.Contains(body, `"resume":`) {
		t.Fatalf("%d %s", status, body)
	}
}

func requireRunBody(t *testing.T, served *servedAPI, id, want string) {
	t.Helper()
	status, body := served.call(t, "GET", "/runs/"+id, "")
	if status != http.StatusOK || !strings.Contains(body, want) {
		t.Fatalf("%d, want %s in %s", status, want, body)
	}
}
