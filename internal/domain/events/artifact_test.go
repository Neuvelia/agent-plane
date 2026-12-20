package events

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

var artifactHash = strings.Repeat("ab", 32)

func storedArtifact() ArtifactRecordedPayload {
	return ArtifactRecordedPayload{ArtifactID: artifactIDPrefix + artifactHash, Type: ArtifactLog, MediaType: "text/plain; charset=utf-8",
		SizeBytes: 12, SHA256: artifactHash, Stream: Stderr, RedactionsApplied: true}
}

func artifactEvent(schema int, p ArtifactRecordedPayload) Event {
	e := runContextEvent(schema, p, ArtifactRecorded)
	e.AttemptID = "att"
	return e
}

func TestArtifactRecordedRoundTripsAndClones(t *testing.T) {
	want := storedArtifact()
	data, err := json.Marshal(artifactEvent(SchemaArtifactRecorded, want))
	if err != nil {
		t.Fatal(err)
	}
	var back Event
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if got, ok := back.Payload.(ArtifactRecordedPayload); !ok || got != want {
		t.Fatalf("round trip = %#v", back.Payload)
	}
	if cloned, ok := ClonePayload(back.Payload).(ArtifactRecordedPayload); !ok || cloned != want {
		t.Fatalf("clone = %#v", cloned)
	}
	if SchemaVersion < SchemaArtifactRecorded {
		t.Fatalf("SchemaVersion = %d, want at least %d", SchemaVersion, SchemaArtifactRecorded)
	}
}

func TestArtifactRecordedAcceptsContentlessAndFailureFacts(t *testing.T) {
	noRoom := ArtifactRecordedPayload{Type: ArtifactLog, MediaType: "text/plain", Stream: Stdout, Truncated: true, OmittedBytes: 40}
	failed := noRoom
	failed.Failure = ArtifactFailureWriteFailed
	other := storedArtifact()
	other.Type, other.Stream = ArtifactReport, ""
	for name, p := range map[string]ArtifactRecordedPayload{"no room": noRoom, "write failed": failed, "non-log without stream": other} {
		if _, err := json.Marshal(artifactEvent(SchemaArtifactRecorded, p)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestArtifactRecordedRejectsInvalidFacts(t *testing.T) {
	cases := map[string]func(*ArtifactRecordedPayload){
		"unknown type":          func(p *ArtifactRecordedPayload) { p.Type = "movie" },
		"empty type":            func(p *ArtifactRecordedPayload) { p.Type = "" },
		"empty media type":      func(p *ArtifactRecordedPayload) { p.MediaType = "" },
		"long media type":       func(p *ArtifactRecordedPayload) { p.MediaType = strings.Repeat("a", MaxArtifactMediaType+1) },
		"newline in media type": func(p *ArtifactRecordedPayload) { p.MediaType = "text/plain\n" },
		"log without stream":    func(p *ArtifactRecordedPayload) { p.Stream = "" },
		"unknown stream":        func(p *ArtifactRecordedPayload) { p.Stream = "stdin" },
		"negative size":         func(p *ArtifactRecordedPayload) { p.SizeBytes = -1 },
		"negative omitted":      func(p *ArtifactRecordedPayload) { p.OmittedBytes = -1 },
		"omitted without cut":   func(p *ArtifactRecordedPayload) { p.OmittedBytes = 5 },
		"non-hex hash":          func(p *ArtifactRecordedPayload) { p.SHA256 = strings.Repeat("g", 64) },
		"upper-case hash":       func(p *ArtifactRecordedPayload) { p.SHA256 = strings.ToUpper(artifactHash) },
		"short hash":            func(p *ArtifactRecordedPayload) { p.SHA256 = artifactHash[:62] },
		"id not matching hash":  func(p *ArtifactRecordedPayload) { p.ArtifactID = artifactIDPrefix + strings.Repeat("cd", 32) },
		"id without prefix":     func(p *ArtifactRecordedPayload) { p.ArtifactID = artifactHash },
		"missing id":            func(p *ArtifactRecordedPayload) { p.ArtifactID = "" },
		"unknown failure":       func(p *ArtifactRecordedPayload) { *p = failedArtifact(); p.Failure = "disk_full" },
		"failure with size":     func(p *ArtifactRecordedPayload) { p.Failure = ArtifactFailureWriteFailed; p.Truncated = true },
		"failure not truncated": func(p *ArtifactRecordedPayload) { *p = failedArtifact(); p.Truncated = false },
		"empty with hash":       func(p *ArtifactRecordedPayload) { *p = failedArtifact(); p.SHA256 = artifactHash },
		"empty with artifact id": func(p *ArtifactRecordedPayload) {
			*p = failedArtifact()
			p.ArtifactID = artifactIDPrefix + artifactHash
		},
	}
	for name, mutate := range cases {
		p := storedArtifact()
		mutate(&p)
		if _, err := json.Marshal(artifactEvent(SchemaArtifactRecorded, p)); err == nil {
			t.Errorf("%s must be rejected", name)
		}
	}
	for name, mutate := range map[string]func(*Event){
		"missing node":     func(e *Event) { e.NodeID = "" },
		"missing node run": func(e *Event) { e.NodeRunID = "" },
	} {
		e := artifactEvent(SchemaArtifactRecorded, storedArtifact())
		mutate(&e)
		if _, err := json.Marshal(e); err == nil {
			t.Errorf("%s must be rejected", name)
		}
	}
}

func failedArtifact() ArtifactRecordedPayload {
	return ArtifactRecordedPayload{Type: ArtifactLog, MediaType: "text/plain", Stream: Stdout, Truncated: true, OmittedBytes: 9, Failure: ArtifactFailureWriteFailed}
}

func TestArtifactRecordedIsRejectedBelowSchema18(t *testing.T) {
	data, err := json.Marshal(artifactEvent(SchemaArtifactRecorded, storedArtifact()))
	if err != nil {
		t.Fatal(err)
	}
	older := strings.Replace(string(data), fmt.Sprintf(`"event_schema_version":%d`, SchemaArtifactRecorded), fmt.Sprintf(`"event_schema_version":%d`, SchemaArtifactRecorded-1), 1)
	var back Event
	if err := json.Unmarshal([]byte(older), &back); err == nil || !strings.Contains(err.Error(), "requires schema") {
		t.Fatalf("schema %d must not decode artifact_recorded: %v", SchemaArtifactRecorded-1, err)
	}
	if _, err := json.Marshal(artifactEvent(SchemaArtifactRecorded-1, storedArtifact())); err == nil {
		t.Fatal("artifact_recorded must not be written below its schema")
	}
	future := strings.Replace(string(data), fmt.Sprintf(`"event_schema_version":%d`, SchemaArtifactRecorded), fmt.Sprintf(`"event_schema_version":%d`, SchemaVersion+1), 1)
	if err := json.Unmarshal([]byte(future), &back); err == nil || !strings.Contains(err.Error(), "unsupported event schema version") {
		t.Fatalf("a newer schema is unsupported for this reader: %v", err)
	}
}

func TestArtifactRecordedDecodeIsStrict(t *testing.T) {
	data, err := json.Marshal(artifactEvent(SchemaArtifactRecorded, storedArtifact()))
	if err != nil {
		t.Fatal(err)
	}
	extra := strings.Replace(string(data), `"payload":{`, `"payload":{"content":"x",`, 1)
	var back Event
	if err := json.Unmarshal([]byte(extra), &back); err == nil {
		t.Fatal("an unknown payload field must be rejected")
	}
}

// A plain Shell node run has no attempt ID; its artifact is announced with the
// same envelope as its log_chunk events (F3.5 requirement 3).
func TestArtifactRecordedOfANodeRunWithoutAttemptIsValid(t *testing.T) {
	e := artifactEvent(SchemaArtifactRecorded, storedArtifact())
	e.AttemptID = ""
	if _, err := json.Marshal(e); err != nil {
		t.Fatalf("artifact_recorded without attempt_id: %v", err)
	}
}
