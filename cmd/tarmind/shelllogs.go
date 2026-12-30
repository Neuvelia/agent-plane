package main

import (
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/store"
)

// keepShellLogsNotice states, once per run or server start, what
// --keep-shell-logs stores (F3.5 requirement 11, ADR-0074 decision 6).
const keepShellLogsNotice = "tarmind: --keep-shell-logs stores the complete stdout and stderr of Shell nodes in the run store; only --redact-env and secret-reference values are masked\n"

// errKeepShellLogsWithoutStore refuses the flag where the log has nowhere to
// live (ADR-0074 decision 7).
var errKeepShellLogsWithoutStore = errors.New("--keep-shell-logs requires --store-dir")

// lockedWriter serializes warnings from parallel nodes and concurrent runs.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// shellLogStore composes the run store's artifact writer (F3.5 T1) behind
// runtime.ShellLogs for exactly one run. Shell logs and check output of the run
// share one runArtifacts, so they share its per-run byte budget.
type shellLogStore struct {
	artifacts *runArtifacts
	warnings  io.Writer
	what      string // names the lost output in a warning
}

// runArtifacts opens the artifact writer of one run on the first stored byte.
type runArtifacts struct {
	store  store.Store
	mu     sync.Mutex
	writer *store.Artifacts
}

// newShellLogStore returns the Shell log port for one run.
func newShellLogStore(s store.Store, warnings io.Writer) *shellLogStore {
	return &shellLogStore{artifacts: &runArtifacts{store: s}, warnings: warnings, what: "a Shell log"}
}

// configureArtifacts sets the artifact ports of one run that the flags ask for.
// A nil writer means that the flag is off.
func configureArtifacts(opts *runtime.Options, s store.Store, shellLogs, checkOutput io.Writer) {
	artifacts := &runArtifacts{store: s}
	if shellLogs != nil {
		opts.ShellLogs = &shellLogStore{artifacts: artifacts, warnings: shellLogs, what: "a Shell log"}
	}
	if checkOutput != nil {
		opts.CheckOutput = &shellLogStore{artifacts: artifacts, warnings: checkOutput, what: "a check output"}
	}
}

// Begin opens one artifact stream of runID. A failure is warned about here,
// because the event the runtime records carries only the fixed code.
func (s *shellLogStore) Begin(runID events.RunID) (runtime.ShellLogStream, error) {
	writer, err := s.artifacts.open(runID)
	if err != nil {
		s.warn(runID, err)
		return nil, err
	}
	return shellLogStream{stream: writer.Begin(), runID: runID, owner: s}, nil
}

func (s *runArtifacts) open(runID events.RunID) (*store.Artifacts, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.writer != nil {
		return s.writer, nil
	}
	writer, err := s.store.OpenArtifacts(string(runID))
	if err != nil {
		return nil, err
	}
	s.writer = writer
	return writer, nil
}

// warn reports lost output on stderr; the node's result is unchanged (D4).
func (s *shellLogStore) warn(runID events.RunID, err error) {
	_, _ = fmt.Fprintf(s.warnings, "warning: %s of run %s was not stored (write_failed): %v\n", s.what, runID, err)
}

type shellLogStream struct {
	stream *store.ArtifactStream
	runID  events.RunID
	owner  *shellLogStore
}

func (s shellLogStream) Write(data []byte) (int, error) { return s.stream.Write(data) }

func (s shellLogStream) Finish() (runtime.StoredLog, error) {
	result, err := s.stream.Finish()
	if err != nil {
		s.owner.warn(s.runID, err)
		return runtime.StoredLog{}, err
	}
	return runtime.StoredLog{ID: result.ID, SHA256: result.SHA256, Size: result.Size, Stored: result.Stored, Truncated: result.Truncated, Omitted: result.Omitted}, nil
}

// announceKeepShellLogs prints the notice once when the flag is on.
func announceKeepShellLogs(enabled bool, stderr io.Writer) {
	if enabled {
		_, _ = io.WriteString(stderr, keepShellLogsNotice)
	}
}

// artifactWarnings returns stderr, which the caller has made safe for
// concurrent use, or nil when the flag of the artifacts is off.
func artifactWarnings(enabled bool, stderr io.Writer) io.Writer {
	if !enabled {
		return nil
	}
	return stderr
}
