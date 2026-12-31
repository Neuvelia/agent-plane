package worktree

// volumeCaseRules treats every Windows volume as case-insensitive (ADR-0082
// §5). The flag that makes one directory case-sensitive is not read.
func volumeCaseRules(string) (caseRules, error) {
	return caseRules{fold: foldSimple, advice: "rename one of them with git mv and commit"}, nil
}
