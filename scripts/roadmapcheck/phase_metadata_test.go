package main

import (
	"io"
	"strings"
	"testing"
)

// roadmap: REL2-AC2
func TestInvalidPhaseMetadataLeavesFeedUntouched(t *testing.T) {
	for _, tc := range []struct{ old, replacement, want string }{
		{"id: 0", "id: -1", "phase -1: id must be in 0-6"},
		{"id: 0", "id: 7", "phase 7: id must be in 0-6"},
		{`name: "Core"`, `name: "  "`, "phase 0: name must be a nonblank string"},
		{`goal: "Prove semantics."`, "", "phase 0: goal must be a nonblank string"},
		{`release: "v0.1"`, "release: true", "phase 0: release must be a nonblank string"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			phases := strings.Replace(validPhases, tc.old, tc.replacement, 1)
			root := fixture(t, validFeatures, phases, taggedTest)
			writeFile(t, root, feedPath, "previous")
			failed, out := runCheck(t, root, writeStatus)
			if !failed || !strings.Contains(out, "error: "+phasesPath+" "+tc.want+"\n") {
				t.Fatalf("expected %s, got %s", tc.want, out)
			}
			if readFeed(t, root) != "previous" {
				t.Fatal("overwrote the last good feed")
			}
		})
	}
}

func TestPhaseRequiresExplicitIntegerID(t *testing.T) {
	for _, replacement := range []string{"", "id: null", "id: 0.5"} {
		root := fixture(t, validFeatures, strings.Replace(validPhases, "id: 0", replacement, 1), taggedTest)
		if _, _, err := loadRegistry(root); err == nil || err.Error() != phasesPath+": phases[0]: integer id is required" {
			t.Errorf("phase with %q: %v", replacement, err)
		}
	}
	for _, id := range []string{"0", "6"} {
		root := fixture(t, strings.ReplaceAll(validFeatures, "phase: 0", "phase: "+id), strings.Replace(validPhases, "id: 0", "id: "+id, 1), taggedTest)
		if failed, out := runCheck(t, root, writeStatus); failed {
			t.Fatalf("valid phase %s: %s", id, out)
		}
	}
}

// roadmap: REL2-AC2
func TestNullPhaseLeavesFeedUntouched(t *testing.T) {
	for _, entry := range []string{"- null", "-"} {
		t.Run(entry, func(t *testing.T) {
			phases := strings.Replace(validPhases, "demos:", "  "+entry+"\ndemos:", 1)
			root := fixture(t, validFeatures, phases, taggedTest)
			writeFile(t, root, feedPath, "previous")
			_, err := run(root, writeStatus, io.Discard)
			if err == nil || err.Error() != phasesPath+": phases[1]: phase cannot be null" {
				t.Errorf("expected a null phase error at index 1, got %v", err)
			}
			if readFeed(t, root) != "previous" {
				t.Fatal("overwrote the last good feed")
			}
		})
	}
}
