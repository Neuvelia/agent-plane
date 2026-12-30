package main

import (
	"strings"
	"testing"
)

// roadmap: REL1-AC23
func TestReleaseNotesWindows(t *testing.T) {
	checkPreviews(t, func(t *testing.T, _ version, _ bool, text string) {
		if !strings.Contains(text, "Windows is not supported") {
			t.Error("missing Windows limitation")
		}
	})
}
