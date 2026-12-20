package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"agentplane/internal/domain/events"
	"agentplane/internal/store"
)

func seedRunWithArtifact(t *testing.T, dir string) (artifactID string) {
	t.Helper()
	runStore := store.Store{Dir: dir}
	mk := func(seq uint64, typ events.Type, p events.Payload) events.Event {
		return events.Event{SchemaVersion: events.SchemaVersion, Type: typ, Timestamp: time.Now().UTC(), Sequence: seq, RunID: fixtureRunID, GraphID: "g", GraphVersion: "v", Payload: p}
	}
	w := runStore.NewWriter([]byte(fixtureGraph))
	if err := w.Append(mk(1, events.RunStarted, events.RunStartedPayload{NodeCount: 1})); err != nil {
		t.Fatal(err)
	}
	artifacts, err := runStore.OpenArtifacts(fixtureRunID)
	if err != nil {
		t.Fatal(err)
	}
	stream := artifacts.Begin()
	if _, err := stream.Write([]byte("hello\n")); err != nil {
		t.Fatal(err)
	}
	res, err := stream.Finish()
	if err != nil {
		t.Fatal(err)
	}
	recorded := mk(2, events.ArtifactRecorded, events.ArtifactRecordedPayload{ArtifactID: res.ID, Type: events.ArtifactLog, MediaType: "text/plain; charset=utf-8", SizeBytes: res.Size, SHA256: res.SHA256, Stream: events.Stdout})
	recorded.NodeID, recorded.NodeRunID, recorded.AttemptID = "n", "nr", "att"
	failed := mk(3, events.ArtifactRecorded, events.ArtifactRecordedPayload{Type: events.ArtifactLog, MediaType: "text/plain; charset=utf-8", Stream: events.Stderr, Truncated: true, OmittedBytes: 7, Failure: events.ArtifactFailureWriteFailed})
	failed.NodeID, failed.NodeRunID, failed.AttemptID = "n", "nr", "att"
	for _, e := range []events.Event{recorded, failed, mk(4, events.RunFinished, events.RunFinishedPayload{Status: "succeeded"})} {
		if err := w.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return res.ID
}

// roadmap: F3.5-AC2
func TestRunsShowListsArtifactsWithTheirStateAndLocation(t *testing.T) {
	dir := t.TempDir()
	id := seedRunWithArtifact(t, dir)
	var out, errOut bytes.Buffer
	if code := runsCommand("show", []string{fixtureRunID, "--store-dir", dir}, &out, &errOut); code != exitOK {
		t.Fatalf("runs show = %d: %s", code, errOut.String())
	}
	location := store.Store{Dir: dir}.ArtifactLocation(fixtureRunID, id)
	if !strings.Contains(out.String(), "artifact log stdout 6 bytes available node=n attempt=att file="+location) || !strings.Contains(out.String(), "artifact log stderr 0 bytes missing") {
		t.Fatalf("text output lacks the artifacts:\n%s", out.String())
	}
	out.Reset()
	if code := runsCommand("show", []string{fixtureRunID, "--store-dir", dir, "--json"}, &out, &errOut); code != exitOK {
		t.Fatalf("runs show --json = %d", code)
	}
	var doc struct {
		Artifacts []struct {
			ArtifactID string `json:"artifact_id"`
			State      string `json:"state"`
			Location   string `json:"location"`
		} `json:"artifacts"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil || len(doc.Artifacts) != 2 || doc.Artifacts[0].State != "available" || doc.Artifacts[0].Location != location || doc.Artifacts[1].State != "missing" {
		t.Fatalf("json artifacts = %+v (%v)", doc.Artifacts, err)
	}
	if err := os.Remove(location); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := runsCommand("show", []string{fixtureRunID, "--store-dir", dir}, &out, &errOut); code != exitOK || !strings.Contains(out.String(), "log stdout 6 bytes missing") {
		t.Fatalf("a deleted artifact must read missing and the run must still render:\n%s", out.String())
	}
}
