package gitstate

import (
	"maps"
	"testing"
)

func TestIncompleteWorktreesAreTransient(t *testing.T) {
	complete := map[string]string{worktreeKey("w", ""): "present", worktreeKey("w", "commondir"): "c", worktreeKey("w", "gitdir"): "g"}
	adding := map[string]string{worktreeKey("w", ""): "present", worktreeKey("w", "commondir"): "absent", worktreeKey("w", "gitdir"): "absent"}
	before, after := maps.Clone(adding), maps.Clone(complete)
	dropTransientWorktrees(before, after)
	if len(before) != 0 || len(after) != 0 {
		t.Fatalf("a worktree being added was compared: %v %v", before, after)
	}
	changed := maps.Clone(complete)
	changed[worktreeKey("w", "commondir")] = "evil"
	before, after = maps.Clone(complete), changed
	dropTransientWorktrees(before, after)
	if maps.Equal(before, after) {
		t.Fatal("a complete worktree's redirect change was dropped")
	}
}
