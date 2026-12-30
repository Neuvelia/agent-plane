package main

import (
	"strings"
	"testing"
)

// roadmap: REL1-AC23
func TestReleaseNotesVerificationLink(t *testing.T) {
	for _, release := range []version{testVersion, "1.2.3"} {
		tag := "v" + string(release)
		var notes strings.Builder
		if err := run(&notes, []string{"notes", tag}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(notes.String(), "https://github.com/Neuvelia/agent-plane/blob/"+tag+"/docs/install.md#check-the-download") {
			t.Errorf("missing verification link for %s", tag)
		}
	}
}
