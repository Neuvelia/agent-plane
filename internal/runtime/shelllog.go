package runtime

import (
	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// ShellLogs is the port behind --keep-shell-logs (F3.5, ADR-0074 decisions 5-7).
// The runtime opens one stream per Shell attempt and output stream, feeds it the
// redacted bytes that also become log_chunk events, and announces the result
// with artifact_recorded. The composition root supplies a store-backed value
// for exactly one run; the runtime never touches the disk itself (R2, R4).
type ShellLogs interface {
	Begin(runID events.RunID) (ShellLogStream, error)
}

// ShellLogStream receives the bytes of one artifact. Write stores what the caps
// allow and returns an error only for a write failure; Finish seals the file
// before the runtime announces it. A failure never changes the node's result.
type ShellLogStream interface {
	Write(data []byte) (int, error)
	Finish() (StoredLog, error)
}

// StoredLog is what Finish reports. ID and SHA256 are set only when Stored;
// Omitted counts bytes received but not stored because of a cap.
type StoredLog struct {
	ID        string
	SHA256    string
	Size      int64
	Stored    bool
	Truncated bool
	Omitted   int64
}

// logMediaType is the media type of every log and test output artifact.
const logMediaType = "text/plain; charset=utf-8"

// shellLogTap keeps the artifacts of one Shell attempt, one per stream. A nil
// tap (option off or not a Shell node) ignores every call, so the observer
// path needs no branch. Callers serialize write; finish runs after the last write.
type shellLogTap struct {
	logs    ShellLogs
	runID   events.RunID
	kind    events.ArtifactType
	streams map[events.Stream]*shellLogState
}

type shellLogState struct {
	writer   ShellLogStream
	received int64
	failed   bool // Begin failed: nothing of this stream can be stored
}

// newShellLogTap returns a tap only for Shell nodes of a run that keeps logs
// (F3.5 requirement 12): Agent nodes share the observer and never produce one.
func newShellLogTap(logs ShellLogs, runID events.RunID, nodeType string) *shellLogTap {
	if logs == nil || nodeType != nodeTypeShell {
		return nil
	}
	return &shellLogTap{logs: logs, runID: runID, kind: events.ArtifactLog, streams: map[events.Stream]*shellLogState{}}
}

const nodeTypeShell = "shell"

// write hands redacted bytes to the stream's artifact. A zero-length write
// opens nothing, so an empty stream creates no artifact and no event.
func (t *shellLogTap) write(stream events.Stream, data []byte) {
	if t == nil || len(data) == 0 {
		return
	}
	state := t.streams[stream]
	if state == nil {
		state = &shellLogState{}
		t.streams[stream] = state
	}
	state.received += int64(len(data))
	if state.failed {
		return
	}
	if state.writer == nil {
		writer, err := t.logs.Begin(t.runID)
		if err != nil {
			state.failed = true
			return
		}
		state.writer = writer
	}
	// A write error is latched by the stream and returned again by Finish.
	_, _ = state.writer.Write(data)
}

// finish seals every stream that received bytes and returns one
// artifact_recorded payload per stream, stdout first. redacted reports whether
// the redactor replaced anything in that stream.
func (t *shellLogTap) finish(redacted func(events.Stream) bool) []events.ArtifactRecordedPayload {
	if t == nil {
		return nil
	}
	var payloads []events.ArtifactRecordedPayload
	for _, stream := range []events.Stream{events.Stdout, events.Stderr} {
		state := t.streams[stream]
		if state == nil {
			continue
		}
		payload := state.seal(t.kind)
		payload.Stream, payload.RedactionsApplied = stream, redacted(stream)
		payloads = append(payloads, payload)
	}
	return payloads
}

// seal finishes the stream. A failure is recorded as write_failed with every
// received byte omitted (D4): a fixed code, never an OS message or a path.
func (s *shellLogState) seal(kind events.ArtifactType) events.ArtifactRecordedPayload {
	payload := events.ArtifactRecordedPayload{Type: kind, MediaType: logMediaType}
	failed := func() events.ArtifactRecordedPayload {
		payload.Truncated, payload.OmittedBytes, payload.Failure = true, s.received, events.ArtifactFailureWriteFailed
		return payload
	}
	if s.failed {
		return failed()
	}
	stored, err := s.writer.Finish()
	if err != nil {
		return failed()
	}
	if !stored.Stored {
		payload.Truncated, payload.OmittedBytes = true, s.received
		return payload
	}
	payload.ArtifactID, payload.SHA256, payload.SizeBytes = stored.ID, stored.SHA256, stored.Size
	payload.Truncated, payload.OmittedBytes = stored.Truncated, stored.Omitted
	return payload
}

// recordArtifacts appends the artifact_recorded facts of one call. It runs in
// the worker after the final redactor flush, so each event follows the rename
// of its file and precedes the node's terminal event.
func (m *runMachine) recordArtifacts(scope eventScope, payloads []events.ArtifactRecordedPayload) {
	for _, payload := range payloads {
		m.appendEvent(events.Event{Type: events.ArtifactRecorded, NodeID: scope.nodeID, NodeRunID: scope.nodeRunID, AttemptID: scope.attemptID, Payload: payload})
	}
}
