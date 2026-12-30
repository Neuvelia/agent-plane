package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestEvidenceMustBeARepositoryFile(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "repo")
	writeFile(t, root, "pkg/report.md", "evidence")
	writeFile(t, parent, "outside.md", "evidence")
	for _, path := range []string{"../outside.md", filepath.Join(root, "pkg", "report.md"), "pkg", "."} {
		checker := newChecker(root, registry{})
		checker.checkEvidence("REL3", []string{path})
		if checker.out.errorCount() != 1 || !strings.Contains(checker.out[0].Message, path) {
			t.Errorf("want rejection of %q, got %v", path, checker.out)
		}
	}
}

func TestExternalSymlinksCannotSupplyEvidenceOrOrphanTags(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "repo")
	writeFile(t, parent, "other/proof_test.go", taggedTest+tagPrefix+"F7.1-AC9")
	writeFile(t, root, "local_test.go", taggedTest)
	links := map[string]string{"escape_test.go": "../other/proof_test.go", "other": "../other", "alias_test.go": "local_test.go"}
	for name, target := range links {
		if err := os.Symlink(filepath.FromSlash(target), filepath.Join(root, name)); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("symlinks unavailable: %v", err)
			}
			t.Fatal(err)
		}
	}
	checker := newChecker(root, registry{})
	checker.criteria["F0.1-AC1"] = true
	checker.checkEvidence("REL3", []string{"alias_test.go::TestRoundTrip"})
	if len(checker.out) != 0 {
		t.Fatalf("valid local link rejected: %v", checker.out)
	}
	checker.checkEvidence("REL3", []string{"escape_test.go", "other/proof_test.go"})
	if checker.out.errorCount() != 2 {
		t.Fatalf("expected two rejected links, got %v", checker.out)
	}
	checker.out = nil
	checker.checkOrphanTags()
	if len(checker.out) != 1 || checker.out[0].Location != "escape_test.go" || checker.out.errorCount() != 1 {
		t.Fatalf("want scan error for escaping link, got %v", checker.out)
	}
}
