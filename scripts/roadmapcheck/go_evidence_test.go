package main

import (
	"strings"
	"testing"
)

func TestNamedGoEvidenceRequiresATestDeclaration(t *testing.T) {
	const declaration = "func TestRoundTrip(t *testing.T) {}"
	for _, test := range []struct {
		description, source string
		want                bool
	}{
		{"real declaration", declaration, true},
		{"formatted declaration", "func  TestRoundTrip (\n t *testing.T,\n) {}", true},
		{"block comment", "/*\n" + declaration + "\n*/", false},
		{"raw string", "const example = \x60\n" + declaration + "\n\x60", false},
		{"method", "func (r reader) TestRoundTrip(t *testing.T) {}", false},
		{"wrong signature", "func TestRoundTrip() {}", false},
		{"other name", "func TestRoundTripMore(t *testing.T) {}", false},
		{"broken file", declaration + "\nfunc (", false},
	} {
		t.Run(test.description, func(t *testing.T) {
			if got := containsTest("pkg/schema_test.go", "package pkg\n"+test.source, "TestRoundTrip"); got != test.want {
				t.Fatalf("found test = %t, want %t", got, test.want)
			}
		})
	}
}

func TestCommentedGoTestFailsRegistryCheck(t *testing.T) {
	root := fixture(t, validFeatures, validPhases, strings.Replace(taggedTest, "func Test", "/*\nfunc Test", 1)+"*/\n")
	failed, out := runCheck(t, root, writeStatus)
	if !failed || !strings.Contains(out, `evidence pkg/schema_test.go::TestRoundTrip: "TestRoundTrip" not found`) {
		t.Fatalf("want missing test error, got %s", out)
	}
}
