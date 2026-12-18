package scope

import (
	"reflect"
	"testing"
)

func TestNormalizeAndAllows(t *testing.T) {
	rules, err := Normalize([]string{"./src/**", "src/", "src/a.go", "docs/readme.md"})
	if err != nil {
		t.Fatal(err)
	}
	if want := (Rules{"docs/readme.md", "src/", "src/a.go"}); !reflect.DeepEqual(rules, want) {
		t.Fatalf("rules = %v, want %v", rules, want)
	}
	for path, want := range map[string]bool{
		"src/a.go": true, "src/x/y.go": true, "src2/c.go": false, "src": false,
		"docs/readme.md": true, "docs/readme.md2": false, "old.go": false,
	} {
		if got := rules.Allows(path); got != want {
			t.Errorf("Allows(%q) = %v, want %v", path, got, want)
		}
	}
	all, err := Normalize([]string{"."})
	if err != nil || !all.Allows("anything/at/all") {
		t.Fatalf("workspace rule: %v %v", all, err)
	}
	if none, err := Normalize([]string{}); err != nil || none.Allows("a") {
		t.Fatalf("empty rules: %v %v", none, err)
	}
}

func TestNormalizeRejectsUnsupportedPatterns(t *testing.T) {
	for _, bad := range []string{"../src", "/src", "src/../other", "C:/src", "src\\file", "src/*.go", "src/**/more", "", "a?b", "a[b]"} {
		if _, err := Normalize([]string{bad}); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestValidatePatternRejectsEscapingForms(t *testing.T) {
	bad := map[string]string{
		"parent":        "../x",
		"nested parent": "a/../../x",
		"posix abs":     "/etc/passwd",
		"windows abs":   "\\Windows\\System32",
		"drive":         "C:/x",
		"drive bare":    "C:x",
		"unc":           "//server/share/x",
		"unc backslash": "\\\\server\\share",
		"ads":           "file.txt:stream",
		"ads dir":       "dir/file:stream:$DATA",
		"nul":           "a\x00b",
		"empty":         "",
	}
	for name, p := range bad {
		if err := ValidatePattern(p); err == nil {
			t.Errorf("%s: accepted %q", name, p)
		}
	}
	for _, p := range []string{"src/", "src/**", "./", "a/b.go", "dir/..name"} {
		if err := ValidatePattern(p); err != nil {
			t.Errorf("rejected %q: %v", p, err)
		}
	}
}
