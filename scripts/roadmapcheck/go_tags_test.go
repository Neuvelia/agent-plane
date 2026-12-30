package main

import (
	"strings"
	"testing"
)

func TestGoTagsRequireLineComments(t *testing.T) {
	const id = "F0.1-AC1"
	for _, tc := range []struct {
		name, source string
		valid        bool
	}{
		{"quoted", `const example = "// roadmap: F0.1-AC1"`, false},
		{"raw", "const example = \x60\n// roadmap: F0.1-AC1\n\x60", false},
		{"bracketed", `const example = "[F0.1-AC1]"`, false},
		{"prose", "// example roadmap: F0.1-AC1", false},
		{"partial ID", "// roadmap: F0.1-AC1x", false},
		{"multiple", "// roadmap: REL2-AC2, F0.1-AC1 (details)", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			content := strings.Replace(taggedTest, tagPrefix+id, tc.source, 1)
			if containsTest("pkg/schema_test.go", content, id) != tc.valid {
				t.Fatalf("incorrect tag lookup in %s", content)
			}
			root := fixture(t, validFeatures, validPhases, content)
			failed, out := runCheck(t, root, writeStatus)
			if failed == tc.valid || (!tc.valid && !strings.Contains(out, "no evidence test file carries the tag")) {
				t.Fatalf("valid=%v, got %s", tc.valid, out)
			}
		})
	}
}

func TestGoStringsDoNotCreateOrphanWarnings(t *testing.T) {
	root := fixture(t, validFeatures, validPhases, taggedTest+`const example = "// roadmap: F7.1-AC9, [REL9-AC9]"`)
	if failed, out := runCheck(t, root, writeStatus); failed || strings.Contains(out, "names no criterion") {
		t.Fatalf("unexpected findings: %s", out)
	}
}
