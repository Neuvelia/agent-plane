package main

import (
	"strings"
	"testing"
)

// roadmap: F3.7b-AC10
func TestRunsShowPrintsTheArtifactID(t *testing.T) {
	dir := t.TempDir()
	id, _ := seedArtifactStore(t, dir)
	code, out, errout := runsShow(t, dir)
	if code != exitOK || !strings.Contains(out, "\n  "+id+"  build  at-1  log/stdout  ") {
		t.Fatalf("human: %d %q %q", code, out, errout)
	}
	if got := artifactLine(cliArtifact{}); !strings.HasPrefix(got, "  -  ") {
		t.Fatalf("a record without a file: %q", got)
	}
}
