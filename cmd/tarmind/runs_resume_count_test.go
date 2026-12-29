package main

import (
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
)

const resumedRunID = "33333333-3333-4333-8333-333333333333"

func resumeCountEvent(seq uint64, typ events.Type, payload events.Payload) events.Event {
	return events.Event{SchemaVersion: events.SchemaVersion, Type: typ, Timestamp: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC),
		Sequence: seq, RunID: resumedRunID, GraphID: "g", GraphVersion: "sha256-v0:x", Payload: payload}
}

func TestRunsShowReportsResumeCount(t *testing.T) {
	dir := t.TempDir()
	runStore := store.Store{Dir: dir}
	w := runStore.NewWriter([]byte("schema_version: 0\n"))
	if err := w.Append(resumeCountEvent(1, events.RunStarted, events.RunStartedPayload{NodeCount: 1})); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	outputs := func() (string, string, string) {
		t.Helper()
		var texts []string
		for _, args := range [][]string{{"runs", "list"}, {"runs", "show", resumedRunID}, {"runs", "show", resumedRunID, "--json"}} {
			code, stdout, stderr := cli(t, append(args, "--store-dir", dir)...)
			if code != 0 {
				t.Fatalf("%v: %d %s", args, code, stderr)
			}
			texts = append(texts, stdout)
		}
		return texts[0], texts[1], texts[2]
	}
	list, show, document := outputs()
	if strings.Contains(list+show, "resume") || strings.Contains(document, "resume_count") {
		t.Fatalf("a run never resumed must print as before:\n%s%s%s", list, show, document)
	}

	reopened, err := runStore.Reopen(resumedRunID)
	if err != nil {
		t.Fatal(err)
	}
	w, err = reopened.Proceed()
	if err != nil {
		t.Fatal(err)
	}
	payload := events.RunResumedPayload{RuntimeVersion: "v2", Kept: []string{}, Pending: []string{}, Uncertain: []string{}, Retried: []string{}, Waiting: []string{}}
	if err := w.Append(resumeCountEvent(2, events.RunResumed, payload)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	list, show, document = outputs()
	if !strings.Contains(list, "2 events  resumed 1x\n") || !strings.Contains(show, "resume count: 1\n") || !strings.Contains(document, `"resume_count":1`) {
		t.Fatalf("resume count missing:\n%s%s%s", list, show, document)
	}
}
