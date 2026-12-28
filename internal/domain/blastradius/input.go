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

// Permissions are what a node run's policy record says (F3.9d T5). A nil
// *Permissions means no F3.9 data, so a producer stays at least L2.
type Permissions struct {
	// Network is network declared on.
	Network bool
	// Secrets is a non-empty secrets section.
	Secrets bool
	// WritesOutsideWorkspace is a paths.write root that nothing could hold.
	WritesOutsideWorkspace bool
	// Unheld reports that network or paths.write is undeclared, or requested
	// and not applied: nothing then says what the step did, so no L1.
	Unheld bool
}

// OutOfScope is the recorded out_of_scope_write violations of node runs.
type OutOfScope struct {
	// Paths are those the violations list.
	Paths []string
	// Pathless reports a violation that lists none.
	Pathless bool
	// Omitted counts the changes the violations left out of Paths.
	Omitted int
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
	// OutOfScope is nil when no violation was recorded.
	OutOfScope *OutOfScope
	// Unobserved reports a paths.write scan window that could not be read: a
	// missing fact.
	Unobserved bool
	Inherited  *Inherited
}

// Inherited is what abandoned node runs of the node recorded (F3.3-Q14). It is
// read beside the node's own facts and never in their place, so it can only
// raise the level.
type Inherited struct {
	// ChangedFiles are the observed changed paths.
	ChangedFiles []string
	// OutOfScope is nil when no change outside the scope was recorded.
	OutOfScope *OutOfScope
	// Incomplete reports that an attempt recorded no changed files, or that a
	// scope check or a paths.write scan could not run: a missing fact.
	Incomplete bool
	// Permissions is what their policy records say; Unheld also when a run
	// that started has no record. Nil when none started.
	Permissions *Permissions
}
