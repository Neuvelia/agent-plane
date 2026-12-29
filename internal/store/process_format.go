package store

import (
	"math"

	"github.com/Neuvelia/tarmind/internal/proctree"
)

// The owned-process record (ADR-0083) is `<run>/processes.jsonl`: which
// processes this machine may still run after the runner died. It is never run
// state: no node or run status is derived from it. It exists only while a run is
// executed, or when something may be left after it.
const (
	processesFile = "processes.jsonl"
	// ProcessRecordVersion is the format version this build writes.
	ProcessRecordVersion = 1
	// maxProcessRecordBytes bounds the file; process entries stop at
	// maxProcessEntryBytes so that the closing lines always have room.
	maxProcessRecordBytes = 4 << 20
	maxProcessEntryBytes  = 3 << 20
	// maxProcessLineBytes bounds every other line but the bare runner line of a
	// resumed runner that cannot record itself (process_reopen.go), so that there
	// is always room for one.
	maxProcessLineBytes = maxProcessRecordBytes - len("\n{\"type\":\"runner\"}\n")
)

// ProcessKind says what an owned process was started for.
type ProcessKind string

// The kinds of process a run records (ADR-0083, Q5).
const (
	ProcessShell ProcessKind = "shell"
	ProcessAgent ProcessKind = "agent"
	ProcessGate  ProcessKind = "gate"
	ProcessGit   ProcessKind = "git"
)

func (k ProcessKind) known() bool {
	return k == ProcessShell || k == ProcessAgent || k == ProcessGate || k == ProcessGit
}

// ProcessOutcome is what an explicit termination did to a recorded process.
type ProcessOutcome string

// The outcomes a resolved line carries (ADR-0083 decision 5).
const (
	ProcessGraceful      ProcessOutcome = "graceful"
	ProcessForced        ProcessOutcome = "forced"
	ProcessAlreadyExited ProcessOutcome = "already_exited"
	ProcessLeaked        ProcessOutcome = "leaked"
)

func (o ProcessOutcome) known() bool {
	return o == ProcessGraceful || o == ProcessForced || o == ProcessAlreadyExited || o == ProcessLeaked
}

type processLineType string

const (
	runnerLine     processLineType = "runner"
	startingLine   processLineType = "starting"
	startedLine    processLineType = "started"
	endedLine      processLineType = "ended"
	incompleteLine processLineType = "incomplete"
	closedLine     processLineType = "closed"
	resolvedLine   processLineType = "resolved"
)

type incompleteReason string

const (
	writeFailed incompleteReason = "write_failed"
	logFailed   incompleteReason = "log_failed"
	sizeCap     incompleteReason = "size_cap"
)

// processLine is the stored form of every line type. These fields are all the
// file may ever hold: no argv, executable, environment, path or output
// (ADR-0083 decision 6).
type processLine struct {
	Type         processLineType  `json:"type"`
	Version      int              `json:"version,omitempty"`
	BootID       string           `json:"boot_id,omitempty"`
	PIDNamespace uint64           `json:"pid_namespace,omitempty"`
	Entry        uint64           `json:"entry,omitempty"`
	Kind         ProcessKind      `json:"kind,omitempty"`
	NodeID       string           `json:"node_id,omitempty"`
	PID          int              `json:"pid,omitempty"`
	StartTime    *uint64          `json:"start_time,omitempty"`
	Reason       incompleteReason `json:"reason,omitempty"`
	Outcome      ProcessOutcome   `json:"outcome,omitempty"`
}

// valid checks one line on its own. A started pid of 1 or less would address
// "every process" or "my own group" in kill; a runner may be pid 1 of its
// container, because its pid is only compared.
func (l processLine) valid() bool {
	switch l.Type {
	case runnerLine:
		return l.Version > 0 && validPID(l.PID, 1)
	case startingLine:
		return l.Kind.known()
	case startedLine:
		return validPID(l.PID, 2) && l.StartTime != nil
	case resolvedLine:
		return l.Outcome.known()
	case endedLine, incompleteLine, closedLine:
		return true
	}
	return false
}

// validPID also refuses what does not fit the kernel's 32-bit pid: a larger
// number would be cut to another one when it is passed to kill.
func validPID(pid, lowest int) bool { return pid >= lowest && pid <= math.MaxInt32 }

// runnerIdentity describes the runner pid. What cannot be read is left out,
// which a reader takes as "unverifiable".
func runnerIdentity(pid int) processLine {
	line := processLine{Type: runnerLine, Version: ProcessRecordVersion, PID: pid}
	if host, err := proctree.ReadHost(); err == nil {
		line.BootID, line.PIDNamespace = host.BootID, host.PIDNamespace
	}
	if self, err := proctree.ReadProcess(pid); err == nil {
		line.StartTime = &self.Start
	}
	return line
}
