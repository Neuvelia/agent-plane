package worktree

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Every worktree directory starts with directoryPrefix, so one left by a crash
// is recognisable.
const directoryPrefix = "agentplane-"

func longDirectoryName(runID, nodeRunID string) string {
	return directoryPrefix + runID + "-" + nodeRunID
}

// shortDirectoryName has a fixed length of 27. Create refuses an existing
// directory, so a hash collision fails and never reuses one.
func shortDirectoryName(runID, nodeRunID string) string {
	sum := sha256.Sum256([]byte(runID + "/" + nodeRunID))
	return directoryPrefix + hex.EncodeToString(sum[:8])
}

// checkPathLength refuses a base tree with a path that would exceed limit
// UTF-16 units below a worktree in root. files is NUL-separated.
func checkPathLength(root, files string, limit int) error {
	budget := limit - pathUnits(filepath.Join(root, shortDirectoryName("", ""))) - 1
	longest, length := "", 0
	for _, file := range strings.Split(files, "\x00") {
		if n := pathUnits(file); n > length {
			longest, length = file, n
		}
	}
	if length <= budget {
		return nil
	}
	return fail(CodePathTooLong, fmt.Sprintf("the tracked path %s has %d characters, but only %d fit below the worktree root; choose a shorter directory with --worktree-root", strconv.Quote(longest), length, max(budget, 0)), nil)
}

func pathUnits(path string) int { return len(utf16.Encode([]rune(path))) }
