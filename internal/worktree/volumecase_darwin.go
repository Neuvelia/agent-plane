package worktree

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// pcCaseSensitive is _PC_CASE_SENSITIVE of <sys/unistd.h>, which the unix
// package does not name.
const pcCaseSensitive = 11

// volumeCaseRules asks the volume that holds dir, without writing to it.
func volumeCaseRules(dir string) (caseRules, error) {
	answer, err := unix.Pathconf(dir, pcCaseSensitive)
	if err != nil {
		return caseRules{}, err
	}
	switch answer {
	case 0:
		return caseRules{fold: foldFull, advice: "rename one of them with git mv and commit, or choose a worktree root on a case-sensitive volume with --worktree-root"}, nil
	case 1:
		return caseRules{}, nil
	}
	return caseRules{}, fmt.Errorf("unexpected answer %d about case sensitivity", answer)
}
