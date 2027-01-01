package resume

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// Code identifies why a run cannot be resumed.
type Code string

// Refusal codes (F3.3 FR2). Every one leaves the event log unchanged.
const (
	CodeLocked           Code = "E_RESUME_LOCKED"
	CodeTerminal         Code = "E_RESUME_TERMINAL"
	CodeGraphChanged     Code = "E_RESUME_GRAPH_CHANGED"
	CodeValuesMissing    Code = "E_RESUME_VALUES_MISSING"
	CodeValueCorrupt     Code = "E_RESUME_VALUE_CORRUPT"
	CodeWorkspaceMissing Code = "E_RESUME_WORKSPACE_MISSING"
	CodeUncertainNodes   Code = "E_RESUME_UNCERTAIN_NODES"
	CodeRunnerAlive      Code = "E_RESUME_RUNNER_ALIVE"
	CodeOrphanAlive      Code = "E_RESUME_ORPHAN_ALIVE"
	CodeScopeViolation   Code = "E_RESUME_SCOPE_VIOLATION"
	// CodeStoreInWorkspace refuses a run whose store lies in the workspace of
	// an Agent node without isolation; the caller checks it, not Build.
	CodeStoreInWorkspace Code = "E_RESUME_STORE_IN_WORKSPACE"
	CodePolicyBlocked    Code = "E_RESUME_POLICY_BLOCKED"
	// CodeWorkspaceView refuses a graph with workspace_view: integrated: a
	// resume does not rebuild views yet (F3.1b, ADR-0077).
	CodeWorkspaceView Code = "E_RESUME_WORKSPACE_VIEW"
	// CodeSecretSearch refuses to run a node again in enforce mode over a shared
	// workspace that holds a secret of the node or cannot be searched for it;
	// runtime.Resume checks it last, not Build (ADR-0029, amendment 2026-12-31).
	CodeSecretSearch Code = "E_RESUME_SECRET_SEARCH"
)

// ErrInconsistentLog reports a log whose events contradict each other or the
// graph. It is not a refusal code: such a log is corrupt, and no
// classification derived from it could be trusted.
var ErrInconsistentLog = errors.New("inconsistent event log")

// AffectedValue names a value that cannot be rehydrated: an output port of
// NodeID, or the graph input Port when NodeID is empty.
type AffectedValue struct {
	NodeID string
	Port   string
	// SHA256 is the expected hash of the value file; empty when none is recorded.
	SHA256 string
}

func (v AffectedValue) String() string {
	name := v.NodeID + ".outputs." + v.Port
	if v.NodeID == "" {
		name = "inputs." + v.Port
	}
	if v.SHA256 == "" {
		return name
	}
	return name + " (sha256 " + v.SHA256 + ")"
}

// UncertainStep is what --retry of one uncertain node does besides running it.
type UncertainStep struct {
	NodeID string
	// DeletesWorktree is the worktree, with all the work in it, that the retry
	// deletes; empty when there is none.
	DeletesWorktree string
	// Decision is the recorded decision of a node that asks again; empty when
	// none is recorded.
	Decision string
}

// Refusal is a typed answer that the run cannot be resumed now. Only the fields
// that belong to Code are set.
type Refusal struct {
	Code Code
	// Detail says what failed; it holds graph identifiers, hashes, the run ID,
	// process ids and, for E_RESUME_SCOPE_VIOLATION, E_RESUME_POLICY_BLOCKED and
	// E_RESUME_SECRET_SEARCH, quoted workspace paths or commands.
	Detail string
	// Nodes lists every uncertain node without --retry, or every node that the
	// policy blocked or does not let run again, sorted.
	Nodes []string
	// PIDs lists every live runner, or every live process of the run, sorted.
	PIDs []int
	// Values lists every missing or corrupt value, sorted by node and port.
	Values []AffectedValue
	// Paths lists what still differs of the abandoned node runs, sorted by node
	// and path. They are workspace names as Git reports them, not redacted. For
	// E_RESUME_POLICY_BLOCKED they are the recorded files that hold a secret, for
	// E_RESUME_SECRET_SEARCH those found now or not read, both redacted.
	Paths []LeftoverPath
	// Worktrees lists the worktree paths that Detail quotes.
	Worktrees []string
	// Steps says, for the uncertain nodes of which there is more to say than
	// their id, what running them again does; sorted as Nodes.
	Steps []UncertainStep
	// RecordedGraph and CurrentGraph are the two hashes of a changed graph.
	RecordedGraph string
	CurrentGraph  string
}

func (r *Refusal) Error() string { return string(r.Code) + ": " + r.Detail }

func refuseGraphChanged(recorded, current string) *Refusal {
	return &Refusal{
		Code: CodeGraphChanged, RecordedGraph: recorded, CurrentGraph: current,
		Detail: fmt.Sprintf("the graph file no longer matches the run: recorded %q, now %q; restore the recorded graph to resume", recorded, current),
	}
}

// uncertainNotes is what the refusal of uncertain nodes says about single nodes.
type uncertainNotes struct{ decided, worktrees map[string]string }

func refuseUncertain(nodes []string, notes uncertainNotes) *Refusal {
	detail := "nodes started without a recorded end and may have had side effects: " + strings.Join(nodes, ", ") + "; pass --retry for each to run it again"
	var named []string
	var steps []UncertainStep
	for _, id := range nodes {
		if step := (UncertainStep{NodeID: id, DeletesWorktree: notes.worktrees[id], Decision: notes.decided[id]}); step.DeletesWorktree != "" || step.Decision != "" {
			steps = append(steps, step)
		}
		if path := notes.worktrees[id]; path != "" {
			detail += fmt.Sprintf("; --retry of node %q deletes its worktree %s with all the work in it", id, strconv.Quote(path))
			named = append(named, path)
		}
		if decision, ok := notes.decided[id]; ok {
			detail += fmt.Sprintf("; node %q was already decided (%s) and asks again when retried", id, decision)
		}
	}
	return &Refusal{Code: CodeUncertainNodes, Nodes: nodes, Worktrees: named, Steps: steps, Detail: detail}
}

func refuseValues(code Code, what string, values []AffectedValue) *Refusal {
	names := make([]string, 0, len(values))
	for _, value := range values {
		// The text shortens a long port or input name; Values keeps it whole.
		shown := AffectedValue{NodeID: value.NodeID, Port: graph.ShownName(value.Port), SHA256: value.SHA256}
		names = append(names, shown.String())
	}
	return &Refusal{Code: code, Values: values, Detail: what + ": " + strings.Join(names, ", ")}
}

func refuseViews(nodes []string) *Refusal {
	return &Refusal{Code: CodeWorkspaceView, Nodes: nodes,
		Detail: "a run of a graph with workspace_view: integrated cannot be resumed; start a new run: " + strings.Join(nodes, ", ")}
}
