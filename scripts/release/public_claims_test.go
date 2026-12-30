package main

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// roadmap: REL1-AC23
func TestPublicReleaseClaims(t *testing.T) {
	var notes strings.Builder
	if err := writeNotes(&notes, testVersion); err != nil {
		t.Fatal(err)
	}
	checkReleaseClaims(t, "release notes", notes.String())
	for _, name := range []string{"README.md", "docs/install.md"} {
		checkReleaseClaims(t, name, string(read(t, filepath.Join("..", "..", name))))
	}
	for _, platform := range targets {
		name := filepath.Join(t.TempDir(), "README")
		if err := writeReadme(name, testVersion, platform); err != nil {
			t.Fatal(err)
		}
		checkReleaseClaims(t, platform.archiveName(testVersion), string(read(t, name)))
	}
}

func checkReleaseClaims(t *testing.T, name, text string) {
	t.Helper()
	plain := strings.ToLower(strings.Join(strings.Fields(text), " "))
	for _, required := range []string{"source-available", "linux", "macos"} {
		if !strings.Contains(plain, required) {
			t.Errorf("%s must mention %q", name, required)
		}
	}
	// Review new Windows mentions individually. A list of positive phrases
	// would miss claims such as adding Windows to a platform table.
	disclaimer := regexp.MustCompile(`\b(?:not open[ -]source|windows is not (?:a supported platform|supported)|no validation record covers a run on windows)\b`)
	claim := regexp.MustCompile(`\b(?:open[ -]source|windows|win32|win64)\b`)
	if match := claim.FindString(disclaimer.ReplaceAllString(plain, "")); match != "" {
		t.Errorf("%s: review %q against the source-available license and Linux/macOS support policy", name, match)
	}
}
