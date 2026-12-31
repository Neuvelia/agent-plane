package worktree

// volumeCaseRules treats every Windows volume as case-insensitive, without
// asking. ADR-0082 has case sensitivity queried and honours the flag that makes
// one directory case-sensitive; that flag is not read (#697).
func volumeCaseRules(string) (caseRules, error) {
	return caseRules{fold: foldUpcase, advice: "rename one of them with git mv and commit"}, nil
}
