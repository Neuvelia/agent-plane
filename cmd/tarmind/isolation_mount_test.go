package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// Deleting by force is the general advice after a failed removal; with a mount
// in the worktree it would delete the user's files, so the refusal replaces it.
func TestCLIIsolationShowsCleanupAdviceInsteadOfForcedRemoval(t *testing.T) {
	iso := &run.IsolationResult{Retained: []run.RetainedWorkspace{
		{NodeID: "a", Path: "/w/a", Reason: events.ReleaseCleanupError, CleanupAdvice: "unmount it"},
		{NodeID: "b", Path: "/w/b", Reason: events.ReleaseCleanupError},
	}}
	var human bytes.Buffer
	if err := renderIsolation(&human, iso); err != nil {
		t.Fatal(err)
	}
	if text := human.String(); !strings.Contains(text, "    not removed: unmount it\n") || strings.Contains(text, "--force /w/a") || !strings.Contains(text, "delete it manually: git worktree remove --force /w/b\n") {
		t.Fatalf("human output:\n%s", text)
	}
	encoded, err := json.Marshal(isolationForJSON(iso).Retained)
	if err != nil {
		t.Fatal(err)
	}
	const want = `[{"node_id":"a","path":"/w/a","reason":"cleanup_failed","cleanup_advice":"unmount it"},{"node_id":"b","path":"/w/b","reason":"cleanup_failed"}]`
	if string(encoded) != want {
		t.Fatalf("JSON %s", encoded)
	}
}
