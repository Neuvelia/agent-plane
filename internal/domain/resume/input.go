package resume

import (
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// Facts is what the caller observed, read-only, outside the event log. A lock,
// manifest, workspace or integration ref that was not observed refuses the
// resume, and an owned-process record that was not looked at is an error; a
// resume that only finishes the run needs neither the workspace nor the ref, nor
// any value. RunLimit is the exception: nil cannot be told from "no
// limit".
type Facts struct {
	// LockAcquired reports that the caller holds the run lock, so no other
	// process writes the log.
	LockAcquired bool
	// Processes is what the owned-process record says about who may still
	// execute the run. It holds for every resume.
	Processes ProcessFacts
	// Manifest reports that the run's launch manifest was read and is valid. A
	// run started without --resumable has none.
	Manifest bool
	// Definition and GraphVersion describe the graph file as re-read now, never
	// the copy in the run directory.
	Definition   *graph.Definition
	GraphVersion string
	// GraphInputs maps every graph input supplied at launch to the hash of its
	// value file, as the manifest records it.
	GraphInputs map[string]string
	// ValueFiles holds the state of each value file by hash.
	ValueFiles map[string]ValueFileState
	// RunLimit is the recorded effective run limit: the shorter of the graph
	// limit and the --run-timeout cap of the manifest. Nil means no limit; a caller that sets
	// Manifest must set it whenever a limit was recorded.
	RunLimit *time.Duration
	// Workspace reports that the recorded workspace path still exists.
	Workspace bool
	// Integration is the state of the run's integration ref.
	Integration IntegrationRef
	// Worktrees maps an uncertain isolated node to the worktree of its node run
	// that is provably the run's own, which --retry deletes.
	Worktrees map[string]string
	// LeftWorktrees are the worktrees of ended node runs that were not released
	// and are still on disk, by node ID.
	LeftWorktrees []NodeWorktree
	// Leftovers holds, by node ID, what Git shows of the entries of
	// RetryLeftovers. A retried node with an entry and no observation is an
	// error.
	Leftovers map[string]LeftoverState
	// Redacted reports that the manifest has --redact-env names.
	Redacted bool
}

// ValueFileState is the result of reading one value file. The zero value means
// the file is missing.
type ValueFileState int

const (
	// ValueFileMissing means no readable value file has the hash.
	ValueFileMissing ValueFileState = iota
	// ValueFileVerified means the content matches the hash.
	ValueFileVerified
	// ValueFileCorrupt means the content does not match the hash.
	ValueFileCorrupt
)

// IntegrationRef is the observed state of the run-scoped integration ref of
// isolated units (F3.1).
type IntegrationRef struct {
	// Ref is the name of the ref, for the operator.
	Ref string
	// Observed reports that the ref was looked up, also when it does not exist.
	Observed bool
	// Tip is the commit the ref points to; empty when the ref does not exist.
	Tip string
	// TipParents are the parents of Tip in order.
	TipParents []string
	// UnitTips maps a node ID to the commit its unit ref points to; a node
	// without a unit ref is absent.
	UnitTips map[string]string
	// Problem says why the history cannot be used at all: another repository, a
	// base commit that is gone, a lock file or a symbolic ref. It is shown to the
	// operator, so it must be safe to print.
	Problem string
	// BlockedUnits maps a node ID to why its unit ref cannot be written. It
	// counts only for a node that the resume runs.
	BlockedUnits map[string]string
}

// Selection holds the operator's node flags in the order they were given. The
// entries are untrusted text.
type Selection struct {
	Retry   []string
	Approve []string
	Reject  []string
}
