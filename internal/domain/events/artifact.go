package events

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// SchemaArtifactRecorded is the first event schema (18, ADR-0074, F3.5) that
// carries artifact_recorded. A reader of schema 17 or older rejects a newer
// log with "unsupported event schema version", so an older build reports such a
// run as unsupported and never modifies it (ADR-0027 decision 3).
const SchemaArtifactRecorded = 18

// ArtifactRecorded announces one stored run artifact. It carries metadata only,
// never content (ADR-0074 decision 3). The producer is the event envelope
// (node_id, node_run_id and, for a loop attempt, attempt_id), the same fields
// log_chunk uses.
const ArtifactRecorded Type = "artifact_recorded"

// ArtifactType is the closed vocabulary of artifact kinds. Version 1 of the
// store produces only ArtifactLog; the others are reserved by ADR-0074.
type ArtifactType string

// The artifact types ADR-0074 names.
const (
	ArtifactLog        ArtifactType = "log"
	ArtifactDiff       ArtifactType = "diff"
	ArtifactJSON       ArtifactType = "json"
	ArtifactReport     ArtifactType = "report"
	ArtifactPatch      ArtifactType = "patch"
	ArtifactTestOutput ArtifactType = "test_output"
)

// ArtifactFailureWriteFailed is the only failure code: the artifact could not be
// written. It is a fixed code, never an OS message or a path.
const ArtifactFailureWriteFailed = "write_failed"

// MaxArtifactMediaType bounds media_type in bytes.
const MaxArtifactMediaType = 128

const (
	artifactIDPrefix = "sha256-"
	sha256HexLen     = 64
)

var artifactHashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ArtifactRecordedPayload is the metadata of one artifact. ArtifactID and
// SHA256 are empty exactly when SizeBytes is 0: a stream that had no room left,
// or a failed write, creates no file and so has no content hash.
type ArtifactRecordedPayload struct {
	ArtifactID string       `json:"artifact_id,omitempty"`
	Type       ArtifactType `json:"type"`
	MediaType  string       `json:"media_type"`
	SizeBytes  int64        `json:"size_bytes"`
	SHA256     string       `json:"sha256,omitempty"`
	// Stream is stdout or stderr, required for a log.
	Stream Stream `json:"stream,omitempty"`
	// Truncated and OmittedBytes report bytes past a cap or lost to a failure.
	Truncated    bool  `json:"truncated"`
	OmittedBytes int64 `json:"omitted_bytes"`
	// RedactionsApplied records that at least one replacement happened.
	RedactionsApplied bool `json:"redactions_applied"`
	// Failure is empty or ArtifactFailureWriteFailed.
	Failure string `json:"failure,omitempty"`
}

func (ArtifactRecordedPayload) eventPayload() {}

// ValidArtifactType reports whether t is in the closed vocabulary.
func ValidArtifactType(t ArtifactType) bool {
	switch t {
	case ArtifactLog, ArtifactDiff, ArtifactJSON, ArtifactReport, ArtifactPatch, ArtifactTestOutput:
		return true
	}
	return false
}

func validateArtifactRecorded(e Event, p ArtifactRecordedPayload) error {
	if e.SchemaVersion != 0 && e.SchemaVersion < SchemaArtifactRecorded {
		return fmt.Errorf("%s requires schema %d", ArtifactRecorded, SchemaArtifactRecorded)
	}
	// The producer is the envelope as for log_chunk: a loop attempt carries its
	// attempt ID, a plain Shell node run has none (F3.5 requirement 3).
	if e.NodeID == "" || e.NodeRunID == "" {
		return errors.New("artifact_recorded requires node and node-run IDs")
	}
	if !ValidArtifactType(p.Type) {
		return fmt.Errorf("invalid artifact_recorded type %q", p.Type)
	}
	if err := validateArtifactMedia(p); err != nil {
		return err
	}
	if err := validateArtifactCounts(p); err != nil {
		return err
	}
	return validateArtifactIdentity(p)
}

func validateArtifactMedia(p ArtifactRecordedPayload) error {
	if p.MediaType == "" || len(p.MediaType) > MaxArtifactMediaType || !utf8.ValidString(p.MediaType) || strings.ContainsAny(p.MediaType, "\x00\r\n") {
		return errors.New("invalid artifact_recorded media_type")
	}
	switch p.Stream {
	case Stdout, Stderr:
	case "":
		if p.Type == ArtifactLog {
			return errors.New("artifact_recorded log requires a stream")
		}
	default:
		return fmt.Errorf("invalid artifact_recorded stream %q", p.Stream)
	}
	return nil
}

func validateArtifactCounts(p ArtifactRecordedPayload) error {
	if p.SizeBytes < 0 || p.OmittedBytes < 0 {
		return errors.New("artifact_recorded sizes must not be negative")
	}
	if p.OmittedBytes > 0 && !p.Truncated {
		return errors.New("artifact_recorded omitted_bytes requires truncated")
	}
	switch p.Failure {
	case "":
	case ArtifactFailureWriteFailed:
		if p.SizeBytes != 0 || !p.Truncated {
			return errors.New("artifact_recorded failure requires size_bytes 0 and truncated")
		}
	default:
		return fmt.Errorf("invalid artifact_recorded failure %q", p.Failure)
	}
	return nil
}

// validateArtifactIdentity requires the id and hash of a stored file and
// forbids both when no file exists.
func validateArtifactIdentity(p ArtifactRecordedPayload) error {
	if p.SizeBytes == 0 {
		if p.ArtifactID != "" || p.SHA256 != "" {
			return errors.New("artifact_recorded without content must not carry an id or hash")
		}
		return nil
	}
	if !artifactHashPattern.MatchString(p.SHA256) {
		return errors.New("artifact_recorded sha256 must be 64 lowercase hex digits")
	}
	if p.ArtifactID != artifactIDPrefix+p.SHA256 {
		return errors.New("artifact_recorded artifact_id must be sha256-<sha256>")
	}
	return nil
}
