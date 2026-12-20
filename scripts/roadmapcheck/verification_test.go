package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// verificationJSON is a badge source that agrees with validFeatures: F0.1 is
// done, F0.1-AC1 is met and F0.2-AC1 is open.
const verificationJSON = `{
  "version": 1,
  "adapters": {
    "first": { "verified_by": "F0.1", "met": true },
    "second": { "criterion": "F0.1-AC1", "met": true },
    "third": { "criterion": "F0.2-AC1", "met": false }
  }
}
`

func writeVerification(t *testing.T, root, content string) {
	t.Helper()
	path := filepath.Join(root, verificationPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// roadmap: F2.14-AC2
func TestVerificationSourceThatAgreesWithTheRegistryPasses(t *testing.T) {
	root := fixture(t, validFeatures, validPhases, taggedTest)
	writeVerification(t, root, verificationJSON)
	if failed, out := runCheck(t, root, writeStatus); failed {
		t.Fatalf("agreeing badge source rejected:\n%s", out)
	}
}

// roadmap: F2.14-AC2
func TestVerificationSourceThatDisagreesWithTheRegistryFails(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    string
	}{
		{"open criterion marked met", strings.Replace(verificationJSON, `"F0.2-AC1", "met": false`, `"F0.2-AC1", "met": true`, 1),
			"third: met is true but F0.2-AC1 is open"},
		{"met criterion marked unmet", strings.Replace(verificationJSON, `"F0.1-AC1", "met": true`, `"F0.1-AC1", "met": false`, 1),
			"second: met is false but F0.1-AC1 is met"},
		{"done feature marked unmet", strings.Replace(verificationJSON, `"F0.1", "met": true`, `"F0.1", "met": false`, 1),
			"first: met is false but F0.1 is done"},
		{"unknown criterion", strings.Replace(verificationJSON, "F0.2-AC1", "F0.2-AC9", 1),
			"third: F0.2-AC9 is not in docs/roadmap/features.yaml"},
		{"unknown feature", strings.Replace(verificationJSON, `"verified_by": "F0.1"`, `"verified_by": "F9.9"`, 1),
			"first: F9.9 is not in docs/roadmap/features.yaml"},
		{"both proofs", strings.Replace(verificationJSON, `"verified_by": "F0.1",`, `"verified_by": "F0.1", "criterion": "F0.1-AC1",`, 1),
			"first: name exactly one of criterion or verified_by"},
		{"met missing", strings.Replace(verificationJSON, `"F0.2-AC1", "met": false`, `"F0.2-AC1"`, 1),
			"third: met is required"},
		{"unknown key", strings.Replace(verificationJSON, `"met": false`, `"met": false, "colour": "red"`, 1),
			`unknown field "colour"`},
		{"wrong version", strings.Replace(verificationJSON, `"version": 1`, `"version": 2`, 1),
			"version must be 1, got 2"},
		{"no adapters", `{"version": 1, "adapters": {}}`,
			"adapters must list every adapter"},
		{"trailing data", verificationJSON + "{}",
			"data after the top-level object"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := fixture(t, validFeatures, validPhases, taggedTest)
			writeVerification(t, root, tc.content)
			failed, out := runCheck(t, root, writeStatus)
			if !failed || !strings.Contains(out, tc.want) {
				t.Fatalf("want failure containing %q, got failed=%v:\n%s", tc.want, failed, out)
			}
		})
	}
}

// roadmap: F2.14-AC2
func TestMissingVerificationSourceFailsWhereTheDesktopExists(t *testing.T) {
	root := fixture(t, validFeatures, validPhases, taggedTest)
	if err := os.MkdirAll(filepath.Join(root, filepath.Dir(verificationPath)), 0o755); err != nil {
		t.Fatal(err)
	}
	failed, out := runCheck(t, root, writeStatus)
	if !failed || !strings.Contains(out, verificationPath+": missing") {
		t.Fatalf("want a missing badge source to fail, got failed=%v:\n%s", failed, out)
	}
}
