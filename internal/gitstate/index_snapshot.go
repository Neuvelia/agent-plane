package gitstate

import (
	"bytes"
	"context"
	"strings"
)

// CheckIndex reports whether the index of root can be captured: it lists the
// index as Capture does and reads no file, so it is cheap enough for a
// preflight. A nil answer does not promise a capture: that also fails on an
// untracked nested repository or a file it cannot read.
func CheckIndex(ctx context.Context, root string) error {
	_, err := indexSnapshot(ctx, root)
	return err
}

// indexSnapshot is the index part of a snapshot. Submodules and unresolved merge
// stages are refused: their content has no single recorded state.
func indexSnapshot(ctx context.Context, dir string) (gitSnapshot, error) {
	entries, err := observeIndex(ctx, dir)
	if err != nil {
		return nil, err
	}
	result := gitSnapshot{}
	for _, entry := range bytes.Split(entries, []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		header, path, ok := strings.Cut(string(entry), "\t")
		parts := strings.Fields(header)
		if !ok || len(parts) != 3 || parts[2] != "0" || parts[0] == "160000" {
			return nil, fail("git", "unresolved index stages or submodules are unsupported", nil)
		}
		result[path] = fileState{Index: header}
	}
	return result, nil
}
