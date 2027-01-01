//go:build !windows && !darwin

package worktree

// volumeCaseRules refuses no tree on these systems (ADR-0082 §5 limits
// case_collision to Windows and macOS).
func volumeCaseRules(string) (caseRules, error) { return caseRules{}, nil }
