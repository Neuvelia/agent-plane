package worktree

// volumeCaseRules treats every Windows volume as case-insensitive, without
// asking: the flag that makes one directory case-sensitive is not read
// (ADR-0082, amendment of 2027-01-01).
func volumeCaseRules(string) (caseRules, error) {
	return caseRules{fold: foldUpcase, advice: renameAdvice}, nil
}
