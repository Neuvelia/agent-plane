package main

import (
	"regexp"
	"slices"
	"testing"
)

// roadmap: REL1-AC23
func TestReleaseNotesVersions(t *testing.T) {
	checkPreviews(t, func(t *testing.T, release version, desktop bool, text string) {
		placeholder := regexp.MustCompile(`(?i)\{\{|\$\{|<no value>|\bv?(?:x\.y\.z|(?-i:VERSION|TAG)|0\.0\.0-dev)\b`)
		if match := placeholder.FindString(text); match != "" {
			t.Errorf("review possible version placeholder %q", match)
		}
		guide := "https://github.com/Neuvelia/agent-plane/blob/v" + string(release) + "/docs/install.md#"
		want := []string{guide + "check-the-download", guide + "command-line-tool"}
		if desktop {
			want = append(want, guide+"desktop-app")
		}
		got := regexp.MustCompile(`https://[^)\s]+/docs/install\.md[^)\s]*`).FindAllString(text, -1)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("installation guide links = %q, want %q", got, want)
		}
	})
}
