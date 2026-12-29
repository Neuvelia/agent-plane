package run

// GitControlChange is the finding that an agent changed the Git control files of
// its workspace (hooks, config, redirects), which the user's next Git command
// reads. The Git guard sets it as the cause of its error only when it observed a
// change, not when it could not look. The finding is the node's own failure also
// in a run that a hangup suspends: a retry would take the changed files as its
// baseline and never report them (ADR-0091 section 3).
type GitControlChange struct {
	// Cause is why the guard could not finish beside the change, or nil.
	Cause error
}

func (*GitControlChange) Error() string { return "Git control files changed during execution" }

// Unwrap exposes the retained cause to errors.Is and errors.As.
func (e *GitControlChange) Unwrap() error { return e.Cause }
