package main

import (
	"strings"
	"testing"
)

// roadmap: REL1-AC23
func TestReleaseNotesArchitecture(t *testing.T) {
	checkPreviews(t, func(t *testing.T, _ version, desktop bool, text string) {
		for _, expected := range []string{"uname -m", "x86_64", "aarch64", "About This Mac"} {
			if !strings.Contains(text, expected) {
				t.Errorf("missing %q", expected)
			}
		}
		if strings.Contains(text, "Intel installer is labeled `x64`") != desktop {
			t.Error("wrong installer guidance")
		}
	})
}
