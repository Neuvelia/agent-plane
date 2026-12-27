package blastradius

// Kind is the closed set of node shapes the table distinguishes. The zero
// value is not a kind; Compute maps it to L3 computation_failed.
type Kind int

// Node kinds. A read-only Gate observes the workspace without running a
// command; a command Gate (test_command) runs one, so its effects are unknown.
const (
	KindAgent Kind = iota + 1
	KindShell
	KindHuman
	KindReadOnlyGate
	KindCommandGate
)

// Isolation is where a producer's accepted changes land. The zero value is the
// shared workspace, the conservative default.
type Isolation int

// Isolation values. IsolationWorktree is F3.1 `isolation: worktree`: accepted
// units reach only the run's integrated ref, never the source workspace
// (ADR-0024).
const (
	IsolationShared Isolation = iota
	IsolationWorktree
)

// Provenance tells an observed changed file from a provider claim (F1.8).
type Provenance string

// Changed file provenances. Only ProvenanceObserved counts (F3.9d FR2).
const (
	ProvenanceObserved Provenance = "observed"
	ProvenanceReported Provenance = "reported"
)

// ChangedFile is one node_evidence changed_files entry.
type ChangedFile struct {
	Path       string
	Provenance Provenance
}

// Evidence is the changed files a producer recorded over all attempts of its
// node run. A nil *Evidence means none was recorded (Shell producers today),
// which is a missing fact. Incomplete means an attempt recorded none, also a
// missing fact.
type Evidence struct {
	ChangedFiles []ChangedFile
	Incomplete   bool
}

// ScopeCheck is the changed_files_scope check that covered the attempts. Its
// AllowedPaths is the declared scope. Ran is false when a check of any attempt
// could not run (Git state undeterminable), which is a missing fact.
type ScopeCheck struct {
	AllowedPaths []string
	Ran          bool
}

// Permissions are a node's F3.9 permission declarations (T5). A nil
// *Permissions means no F3.9 data, so a producer stays at least L2.
type Permissions struct {
	Network                bool
	Secrets                bool
	WritesOutsideWorkspace bool
}

// Node holds the deterministic facts about one covered node (F3.9d FR2).
// SecretEnv and EnvironmentRefs hold names only, never values.
type Node struct {
	ID              string
	Kind            Kind
	Isolation       Isolation
	AllowedPaths    []string
	ScopeCheck      *ScopeCheck
	Evidence        *Evidence
	SecretEnv       []string
	EnvironmentRefs []string
	Permissions     *Permissions
	Inherited       *Inherited
}

// Inherited is what abandoned node runs of the node recorded (F3.3-Q14). It is
// read beside the node's own facts and never in their place, so it can only
// raise the level.
type Inherited struct {
	// ChangedFiles are the observed changed paths.
	ChangedFiles []string
	// OutOfScope reports a recorded change outside the scope; OutOfScopePaths
	// names those that were recorded.
	OutOfScope      bool
	OutOfScopePaths []string
	// Incomplete reports that an attempt recorded no changed files, or that a
	// scope check could not run: a missing fact.
	Incomplete bool
}
