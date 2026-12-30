package main

import (
	"regexp"
	"strings"
	"testing"
)

// roadmap: REL1-AC23
func TestReleaseNotesAvailability(t *testing.T) {
	checkPreviews(t, func(t *testing.T, _ version, _ bool, text string) {
		// A draft is private. Review new publication claims before shipping them.
		plain := strings.Join(strings.Fields(strings.ReplaceAll(text, "source-available", "")), " ")
		claim := regexp.MustCompile(`(?i)\b(?:available|published|released|download now|is live)\b`)
		if match := claim.FindString(plain); match != "" {
			t.Errorf("review possible publication claim %q", match)
		}
	})
}
