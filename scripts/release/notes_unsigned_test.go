package main

import (
	"strings"
	"testing"
)

// roadmap: REL1-AC23
func TestReleaseNotesUnsigned(t *testing.T) {
	checkPreviews(t, func(t *testing.T, release version, _ bool, text string) {
		beforeTable, _, found := strings.Cut(text, "| Platform |")
		if !found || strings.Contains(beforeTable, "unsigned pre-release") != release.prerelease() {
			t.Error("wrong warning before the download table")
		}
	})
}
