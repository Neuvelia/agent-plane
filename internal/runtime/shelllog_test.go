package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// memoryLogs is a hand-written fake of the ShellLogs port. It keeps every
// stream in memory and can fail Begin or Write, or report no room left.
type memoryLogs struct {
	mu        sync.Mutex
	streams   []*memoryLog
	runIDs    []events.RunID
	failBegin bool
	failWrite bool
	noRoom    bool
}

type memoryLog struct {
	owner    *memoryLogs
	data     bytes.Buffer
	seen     int64
	finished bool
}

var errFakeDisk = errors.New("fake disk failure")

func (m *memoryLogs) Begin(runID events.RunID) (ShellLogStream, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runIDs = append(m.runIDs, runID)
	if m.failBegin {
		return nil, errFakeDisk
	}
	stream := &memoryLog{owner: m}
	m.streams = append(m.streams, stream)
	return stream, nil
}

func (l *memoryLog) Write(data []byte) (int, error) {
	if l.owner.failWrite {
		return 0, errFakeDisk
	}
	l.seen += int64(len(data))
	if !l.owner.noRoom {
		l.data.Write(data)
	}
	return len(data), nil
}

func (l *memoryLog) Finish() (StoredLog, error) {
	l.finished = true
	if l.owner.failWrite {
		return StoredLog{}, errFakeDisk
	}
	if l.data.Len() == 0 {
		return StoredLog{Truncated: l.seen > 0, Omitted: l.seen}, nil
	}
	sum := sha256.Sum256(l.data.Bytes())
	hexSum := hex.EncodeToString(sum[:])
	return StoredLog{ID: "sha256-" + hexSum, SHA256: hexSum, Size: int64(l.data.Len()), Stored: true}, nil
}

func (m *memoryLogs) contents() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, s := range m.streams {
		out = append(out, s.data.String())
	}
	return out
}

func shellLogOptions(logs ShellLogs, redactions ...string) Options {
	return Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}, LogRedactions: redactions, ShellLogs: logs}
}

func artifactEvents(result run.Result) []events.Event {
	var found []events.Event
	for _, e := range result.Events {
		if e.Type == events.ArtifactRecorded {
			found = append(found, e)
		}
	}
	return found
}

func writes(stream string, chunks ...string) streamingExecutorFunc {
	return func(_ context.Context, _ string, _ graph.NodeDefinition, _ map[string]graph.Value, observe func(string, []byte)) (map[string]graph.Value, error) {
		for _, chunk := range chunks {
			observe(stream, []byte(chunk))
		}
		return nil, nil
	}
}

// roadmap: F3.8-AC1
// F3.5 criterion 9 (runtime part): a secret split
// across two writes and one held until the final flush never reaches the
// artifact, and the artifact holds exactly the log_chunk bytes.
func TestShellLogsStoreOnlyRedactedBytesAcrossWritesAndTheFinalFlush(t *testing.T) {
	logs := &memoryLogs{}
	def := definition(map[string]graph.NodeDefinition{"worker": {Type: "shell"}})
	exec := streamingExecutorFunc(func(_ context.Context, _ string, _ graph.NodeDefinition, _ map[string]graph.Value, observe func(string, []byte)) (map[string]graph.Value, error) {
		observe("stdout", []byte("before sec"))
		observe("stderr", []byte("plain error"))
		observe("stdout", []byte("ret middle secret"))
		return nil, nil
	})
	result, err := Run(context.Background(), def, nil, exec, shellLogOptions(logs, "secret", "a-much-longer-secret"))
	if err != nil || result.State != run.RunSucceeded {
		t.Fatalf("run = %v, %v", result.State, err)
	}
	if got := logs.contents(); len(got) != 2 || got[0] != "before *** middle ***" || got[1] != "plain error" {
		t.Fatalf("stored = %q", got)
	}
	if chunks := logChunkBytes(result.Events, events.Stdout); chunks != logs.contents()[0] {
		t.Fatalf("log_chunk stdout %q differs from the artifact %q", chunks, logs.contents()[0])
	}
	recorded := artifactEvents(result)
	if len(recorded) != 2 {
		t.Fatalf("artifact_recorded = %#v", recorded)
	}
	stdout := recorded[0].Payload.(events.ArtifactRecordedPayload)
	stderr := recorded[1].Payload.(events.ArtifactRecordedPayload)
	sum := sha256.Sum256([]byte("before *** middle ***"))
	if stdout.Stream != events.Stdout || !stdout.RedactionsApplied || stdout.SHA256 != hex.EncodeToString(sum[:]) || stdout.SizeBytes != 21 || stdout.Type != events.ArtifactLog || stdout.MediaType != logMediaType {
		t.Fatalf("stdout artifact = %#v", stdout)
	}
	if stderr.Stream != events.Stderr || stderr.RedactionsApplied || stderr.Truncated {
		t.Fatalf("stderr artifact = %#v", stderr)
	}
	if recorded[0].NodeID != "worker" || recorded[0].NodeRunID != result.Nodes[0].NodeRunID || logs.runIDs[0] != result.RunID {
		t.Fatalf("producer = %#v, runs %v", recorded[0], logs.runIDs)
	}
	assertArtifactsBetweenLogsAndTerminal(t, result.Events)
}

// logChunkBytes concatenates the log_chunk data of one stream.
func logChunkBytes(all []events.Event, stream events.Stream) string {
	var data []byte
	for _, e := range all {
		if p, ok := e.Payload.(events.LogChunkPayload); ok && e.Type == events.LogChunk && p.Stream == stream {
			data = append(data, p.Data...)
		}
	}
	return string(data)
}

// assertArtifactsBetweenLogsAndTerminal checks that every artifact_recorded
// follows the node's last log_chunk and precedes its node_finished.
func assertArtifactsBetweenLogsAndTerminal(t *testing.T, all []events.Event) {
	t.Helper()
	lastLog, firstArtifact, finished := -1, -1, -1
	for i, e := range all {
		switch e.Type {
		case events.LogChunk:
			lastLog = i
		case events.ArtifactRecorded:
			if firstArtifact < 0 {
				firstArtifact = i
			}
		case events.NodeFinished:
			finished = i
		}
	}
	if firstArtifact < lastLog || finished < firstArtifact {
		t.Fatalf("order: last log %d, first artifact %d, node_finished %d", lastLog, firstArtifact, finished)
	}
}

// F3.5 criterion 7: without the option nothing is opened or announced, and
// with it a non-Shell node that streams logs through the same observer
// produces no artifact.
func TestShellLogsAreOffByDefaultAndNeverKeptForOtherNodeTypes(t *testing.T) {
	logs := &memoryLogs{}
	off, err := Run(context.Background(), definition(map[string]graph.NodeDefinition{"worker": {Type: "shell"}}), nil, writes("stdout", "hello"), shellLogOptions(nil))
	if err != nil || len(artifactEvents(off)) != 0 {
		t.Fatalf("off: %v %#v", err, artifactEvents(off))
	}
	agentDef := definition(map[string]graph.NodeDefinition{"worker": {Type: "agent"}})
	on, err := Run(context.Background(), agentDef, nil, writes("stdout", "agent output"), shellLogOptions(logs))
	if err != nil || on.State != run.RunSucceeded || len(artifactEvents(on)) != 0 || len(logs.runIDs) != 0 {
		t.Fatalf("agent node: %v %v %#v begins=%d", on.State, err, artifactEvents(on), len(logs.runIDs))
	}
}

// F3.5 criterion 17 (runtime part, D4): a write failure never decides the
// node; the loss is announced with the fixed code and every received byte.
func TestShellLogWriteFailureKeepsTheNodeResultAndAnnouncesTheLoss(t *testing.T) {
	for name, logs := range map[string]*memoryLogs{"begin": {failBegin: true}, "write": {failWrite: true}} {
		t.Run(name, func(t *testing.T) {
			def := definition(map[string]graph.NodeDefinition{"worker": {Type: "shell"}})
			result, err := Run(context.Background(), def, nil, writes("stdout", "12345", "6789"), shellLogOptions(logs))
			if err != nil || result.State != run.RunSucceeded {
				t.Fatalf("run = %v, %v", result.State, err)
			}
			recorded := artifactEvents(result)
			if len(recorded) != 1 {
				t.Fatalf("artifact_recorded = %#v", recorded)
			}
			p := recorded[0].Payload.(events.ArtifactRecordedPayload)
			if p.Failure != events.ArtifactFailureWriteFailed || p.SizeBytes != 0 || !p.Truncated || p.OmittedBytes != 9 || p.ArtifactID != "" || p.SHA256 != "" {
				t.Fatalf("payload = %#v", p)
			}
		})
	}
}

// F3.5 requirement 6: a stream that found no room is announced with size 0;
// an empty stream creates neither an artifact nor an event.
func TestShellLogWithoutRoomIsAnnouncedAndAnEmptyStreamIsNot(t *testing.T) {
	logs := &memoryLogs{noRoom: true}
	def := definition(map[string]graph.NodeDefinition{"worker": {Type: "shell"}})
	result, err := Run(context.Background(), def, nil, writes("stdout", "abcd", ""), shellLogOptions(logs))
	if err != nil || result.State != run.RunSucceeded {
		t.Fatalf("run = %v, %v", result.State, err)
	}
	recorded := artifactEvents(result)
	if len(recorded) != 1 {
		t.Fatalf("artifact_recorded = %#v", recorded)
	}
	p := recorded[0].Payload.(events.ArtifactRecordedPayload)
	if p.Stream != events.Stdout || p.SizeBytes != 0 || !p.Truncated || p.OmittedBytes != 4 || p.Failure != "" {
		t.Fatalf("payload = %#v", p)
	}
}

// F3.5 criterion 12: a node ended by cancellation still stores and announces
// the bytes received before it stopped.
func TestShellLogKeepsTheBytesReceivedBeforeCancellation(t *testing.T) {
	logs := &memoryLogs{}
	def := definition(map[string]graph.NodeDefinition{"worker": {Type: "shell"}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	exec := streamingExecutorFunc(func(ctx context.Context, _ string, _ graph.NodeDefinition, _ map[string]graph.Value, observe func(string, []byte)) (map[string]graph.Value, error) {
		observe("stdout", []byte("partial output"))
		cancel()
		<-ctx.Done()
		return nil, ctx.Err()
	})
	result, _ := Run(ctx, def, nil, exec, shellLogOptions(logs))
	if result.State != run.RunCancelled {
		t.Fatalf("state = %v", result.State)
	}
	recorded := artifactEvents(result)
	if got := logs.contents(); len(got) != 1 || got[0] != "partial output" || len(recorded) != 1 {
		t.Fatalf("stored = %q, events = %#v", got, recorded)
	}
	if p := recorded[0].Payload.(events.ArtifactRecordedPayload); p.SizeBytes != 14 || p.Truncated {
		t.Fatalf("payload = %#v", p)
	}
	assertArtifactsBetweenLogsAndTerminal(t, result.Events)
}

// closingSink is an event sink that accepts events until it is closed and
// refuses every later one, as a run store whose log can no longer be appended.
type closingSink struct {
	mu        sync.Mutex
	closed    atomic.Bool
	persisted []events.Event
}

var errSinkClosed = errors.New("event sink is closed")

func (s *closingSink) persist(e events.Event) error {
	if s.closed.Load() {
		return errSinkClosed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.persisted = append(s.persisted, e)
	return nil
}

// F3.5 criterion 12, closed-sink half: when the event sink is already closed
// as the cancelled node ends, its log is still sealed (the file stays, inert),
// but no artifact_recorded reaches the sink, so the run lists no artifact.
func TestShellLogOfACancelledNodeIsNotAnnouncedOnceTheSinkIsClosed(t *testing.T) {
	logs := &memoryLogs{}
	sink := &closingSink{}
	def := definition(map[string]graph.NodeDefinition{"worker": {Type: "shell"}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	exec := streamingExecutorFunc(func(ctx context.Context, _ string, _ graph.NodeDefinition, _ map[string]graph.Value, observe func(string, []byte)) (map[string]graph.Value, error) {
		observe("stdout", []byte("partial output"))
		sink.closed.Store(true)
		cancel()
		<-ctx.Done()
		return nil, ctx.Err()
	})
	options := shellLogOptions(logs)
	options.Persist = sink.persist
	result, _ := Run(ctx, def, nil, exec, options)
	if !errors.Is(result.PersistError, errSinkClosed) {
		t.Fatalf("persist error = %v, the sink must have refused the later events", result.PersistError)
	}
	if got := logs.contents(); len(got) != 1 || got[0] != "partial output" || !logs.streams[0].finished {
		t.Fatalf("the received bytes must still be sealed: %q", got)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	for _, e := range sink.persisted {
		if e.Type == events.ArtifactRecorded {
			t.Fatalf("a closed sink received %#v", e)
		}
	}
	if len(sink.persisted) == 0 || sink.persisted[0].Type != events.RunStarted {
		t.Fatalf("the sink must have accepted the events before it closed: %#v", sink.persisted)
	}
}
