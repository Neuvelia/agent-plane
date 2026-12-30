package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDecisionRequiresRegularMarkdownFile(t *testing.T) {
	root := filepath.Join(t.TempDir(), "project[1]")
	writeFile(t, root, "docs/adr/0001-record.md/nested", "")
	writeFile(t, root, "docs/adr/0001-.md", "")
	writeFile(t, root, "docs/adr/0001-record.txt", "")
	writeFile(t, filepath.Dir(root), "project1/docs/adr/0001-unrelated.md", "")
	checker := newChecker(root, registry{})
	checker.checkDivergence("REL3", divergence{ADR: "ADR-0001"})
	if checker.out.errorCount() != 1 || !strings.Contains(checker.out[0].Message, "ADR-0001 has no file") {
		t.Fatalf("expected missing decision, got %v", checker.out)
	}
	writeFile(t, root, "docs/adr/0001-real.md", "# decision")
	checker.out = nil
	checker.checkReferences(&feature{ID: "REL3", Decisions: []string{"ADR-0001"}})
	if len(checker.out) != 0 {
		t.Fatalf("valid ADR rejected: %v", checker.out)
	}
}

func TestDecisionCannotEscapeCheckout(t *testing.T) {
	for _, link := range []string{"docs/adr", "docs/adr/0001-link.md"} {
		t.Run(link, func(t *testing.T) {
			parent := t.TempDir()
			root := filepath.Join(parent, "repo")
			target := filepath.Join(parent, "outside")
			writeFile(t, target, "0001-other.md", "# external")
			if strings.HasSuffix(link, ".md") {
				target = filepath.Join(target, "0001-other.md")
			}
			path := filepath.Join(root, link)
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, path); err != nil {
				if runtime.GOOS == "windows" {
					t.Skipf("symlinks unavailable: %v", err)
				}
				t.Fatal(err)
			}
			checker := newChecker(root, registry{})
			checker.checkADR("REL3", "ADR-0001")
			if checker.out.errorCount() != 1 {
				t.Fatalf("external ADR accepted: %v", checker.out)
			}
		})
	}
}
