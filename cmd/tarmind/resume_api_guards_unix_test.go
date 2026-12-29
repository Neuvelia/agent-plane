//go:build linux || darwin

package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/api"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
)

// F3.3 T9: guarantees of the route that need a seam, a process or a symlink.

const hookedToken = "hooked-token"

// hookedServe serves the runs of s with a resumer that calls hooks.
func hookedServe(t *testing.T, s store.Store, hooks resumeHooks) (*api.Hub, string) {
	t.Helper()
	config := serveRunOptions{concurrency: 4, term: termination{grace: time.Second}}
	resumes := serveResumer{store: s, config: config, goos: runtime.GOOS, hooks: hooks}
	server := &api.Server{Token: hookedToken, Store: s, Hub: api.NewHub(), Resume: resumes.resume}
	listening := httptest.NewServer(server.Handler())
	t.Cleanup(listening.Close)
	return server.Hub, listening.URL
}

func hookedCall(ctx context.Context, t *testing.T, method, url, body string) (int, string) {
	t.Helper()
	request, err := http.NewRequestWithContext(ctx, method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+hookedToken)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return 0, err.Error()
	}
	defer func() { _ = response.Body.Close() }()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return response.StatusCode, err.Error()
	}
	return response.StatusCode, string(data)
}

// A resume refused after it opened the run has left the hub by the time the run
// lock is free, so it cannot touch the entry of the next one.
func TestServedResumeLeavesTheHubBeforeItReleasesTheRun(t *testing.T) {
	t.Setenv(deliveryEnvName, deliveryValue)
	dir := t.TempDir()
	path := writeGraph(t, secretGraphText(dumpEnvNode("a", "GH_TOKEN: tok", filepath.Join(t.TempDir(), "dump"))))
	if code, _, errout := cli(t, "run", path, "--store-dir", dir, "--resumable"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	s := store.Store{Dir: dir}
	id, _ := onlyRun(t, dir)
	cutLog(t, s, id, events.NodeStarted, "a")
	unsetEnv(t, deliveryEnvName)
	var hub *api.Hub
	released, listed := false, false
	hub, base := hookedServe(t, s, resumeHooks{released: func() {
		released = true
		_, listed = hub.Live(id)
	}})
	status, body := hookedCall(context.Background(), t, "POST", base+"/runs/"+id+"/resume", `{"retry":["a"]}`)
	if status != http.StatusUnprocessableEntity || !released || listed {
		t.Fatalf("%d %s released=%v listed=%v", status, body, released, listed)
	}
}

// A client that leaves once every check passed still abandons the resume.
func TestServedResumeAbandonedAfterTheChecksAppendsNothing(t *testing.T) {
	s, _, id := cutRun(t)
	before := logBytes(t, s, id)
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	released := make(chan struct{})
	_, base := hookedServe(t, s, resumeHooks{
		beforeBegin: func(run context.Context) {
			leave()
			<-run.Done()
		},
		released: func() { close(released) },
	})
	hookedCall(ctx, t, "POST", base+"/runs/"+id+"/resume", `{"retry":["b"]}`)
	awaitSignal(t, released)
	if after := logBytes(t, s, id); after != before {
		t.Fatalf("the abandoned resume appended %q", after)
	}
}

// resumedFanRun is a run cut while "held" ran, before "quick" started. Both are
// left to a resume, in which held blocks on h.
func resumedFanRun(t *testing.T, h hold) (store.Store, string) {
	t.Helper()
	flag, dir := filepath.Join(t.TempDir(), "block"), t.TempDir()
	node := func(name, script string) string {
		return "  " + name + ":\n    type: shell\n    inputs: {in: {type: string, required: true}}\n    config: {command: /bin/sh, args: [-c, " +
			quote(script) + "], input_env: {in: IN}}\n"
	}
	graph := "schema_version: 0\nid: resumed-fan\ninputs: {}\nnodes:\n  w:\n    type: shell\n    config: {command: /bin/sh, args: [-c, \"printf w\"]}\n    outputs: {stdout: {type: string}}\n" +
		node("held", "if [ -e '"+flag+"' ]; then "+h.script()+"; fi") + node("quick", "printf q") +
		"edges:\n  - {from: w.outputs.stdout, to: held.inputs.in}\n  - {from: w.outputs.stdout, to: quick.inputs.in}\noutputs: {}\n"
	if code, _, errout := cli(t, "run", graphFile(t, graph), "--store-dir", dir, "--resumable"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	s := store.Store{Dir: dir}
	id, _ := onlyRun(t, dir)
	cutLog(t, s, id, events.NodeStarted, "held")
	if err := os.WriteFile(flag, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return s, id
}

// A log lost while a resumed run executes cancels the run and ends its streams
// with the failure.
func TestServedResumeThatLosesItsLogStopsTheRun(t *testing.T) {
	h := newHold(t)
	s, id := resumedFanRun(t, h)
	lost := false // appends are serialized
	_, base := hookedServe(t, s, resumeHooks{beforeAppend: func(e events.Event) error {
		if lost = lost || (e.Type == events.LogChunk && e.NodeID == "quick"); lost {
			return errors.New("the disk is full")
		}
		return nil
	}})
	ctx, done := context.WithTimeout(context.Background(), hangGuard)
	defer done()
	if status, body := hookedCall(ctx, t, "POST", base+"/runs/"+id+"/resume", `{"retry":["held"]}`); status != http.StatusAccepted {
		t.Fatalf("%d %s", status, body)
	}
	_, stream := hookedCall(ctx, t, "GET", base+"/runs/"+id+"/events", "")
	if ctx.Err() != nil || !strings.Contains(stream, "event: error") || !strings.Contains(stream, "could not be stored") {
		t.Fatalf("%v %q", ctx.Err(), stream)
	}
}

// A resumed run writes its own segment of the owned-process record.
func TestResumeAPIRecordsTheProcessesOfTheResumedRun(t *testing.T) {
	h := newHold(t)
	s, id := resumedFanRun(t, h)
	served := serveStore(t, s)
	if answer := postResume(t, served, id, `{"retry":["held"]}`); answer.status != http.StatusAccepted {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
	h.await(t, nil)
	segments, err := s.ReadProcesses(id)
	if err != nil || len(segments) == 0 {
		t.Fatalf("%+v %v", segments, err)
	}
	last := segments[len(segments)-1]
	held := func(e store.ProcessEntry) bool { return e.NodeID == "held" && !e.Ended }
	if last.Runner == nil || last.Runner.PID != os.Getpid() || !slices.ContainsFunc(last.Entries, held) {
		t.Fatalf("%+v", last)
	}
	h.open(t)
	awaitServedEnd(t, served, id)
}

// A workspace recorded through a symlink is the directory `serve` works in.
func TestResumeAPIComparesCanonicalWorkspaces(t *testing.T) {
	s, _, id := cutRun(t)
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	editManifest(t, s, id, func(m map[string]any) { m["workspace_path"] = link })
	if answer := postResume(t, serveStore(t, s), id, `{"retry":["b"]}`); answer.status != http.StatusAccepted {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
}
