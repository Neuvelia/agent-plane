package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// roadmap: REL2-AC2
func TestSpecRequiresRegularMarkdownFile(t *testing.T) {
	const mismatch = " does not match the id: want docs/features/<id>-*.md (a derived entry may use its parent's id)"
	for _, test := range []struct{ path, reason string }{
		{"docs/features/F0.2-validator.txt", mismatch},
		{"docs/features/F0.2-.md", mismatch},
		{"docs/features/F0.2-directory.md", " must be a regular file"},
	} {
		t.Run(test.path, func(t *testing.T) {
			features := strings.Replace(validFeatures, "    depends_on: [\"F0.1\"]", "    spec: "+test.path+"\n    depends_on: [\"F0.1\"]", 1)
			root := fixture(t, features, validPhases, taggedTest)
			if test.path == "docs/features/F0.2-directory.md" {
				writeFile(t, root, test.path+"/nested", "")
			} else {
				writeFile(t, root, test.path, "# spec")
			}
			failed, out := runCheck(t, root, writeStatus)
			want := "error: docs/roadmap/features.yaml:22 F0.2: spec " + test.path + test.reason + "\n"
			if !failed || !strings.Contains(out, want) {
				t.Fatalf("want failure with %q, got %s", want, out)
			}
			if _, err := os.Stat(filepath.Join(root, feedPath)); !os.IsNotExist(err) {
				t.Fatalf("unexpected feed: %v", err)
			}
		})
	}
}

// roadmap: REL2-AC2
func TestSpecScanTreatsRootLiterally(t *testing.T) {
	root := filepath.Join(t.TempDir(), "project[1]")
	writeFile(t, root, "docs/features/F9.9-ghost.md", "# spec")
	checker := newChecker(root, registry{})
	checker.checkSpecFiles()
	want := finding{severityError, "docs/features/F9.9-ghost.md", "spec id F9.9 is not in docs/roadmap/features.yaml"}
	if len(checker.out) != 1 || checker.out[0] != want {
		t.Fatalf("got %v, want %v", checker.out, want)
	}
}
