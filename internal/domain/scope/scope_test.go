package scope

import (
	"reflect"
	"strings"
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
		_, err := Normalize([]string{bad})
		if err == nil {
			t.Errorf("accepted %q", bad)
		} else if bad != "" && strings.Contains(err.Error(), bad) {
			t.Errorf("error echoes rule %q: %v", bad, err)
		}
	}
}

func TestPolicyPatternRejectsEscapingForms(t *testing.T) {
	bad := map[string]string{
		"parent":         "../x",
		"nested parent":  "a/../../x",
		"posix abs":      "/etc/passwd",
		"windows abs":    "\\Windows\\System32",
		"drive":          "C:/x",
		"drive bare":     "C:x",
		"unc":            "//server/share/x",
		"unc backslash":  "\\\\server\\share",
		"ads":            "file.txt:stream",
		"ads dir":        "dir/file:stream:$DATA",
		"nul":            "a\x00b",
		"empty":          "",
		"verbatim":       "\\\\?\\C:\\x",
		"slash verbatim": "//?/C:/x",
		"bare drive":     "C:",
		"inner parent":   "a/../b",
	}
	for name, p := range bad {
		if err := ValidatePattern(p); err == nil {
			t.Errorf("%s: accepted %q", name, p)
		}
	}
	for _, p := range []string{"src/", "src/**", "./", "a/b.go", "dir/..name", "a/./b", "..a/x"} {
		if err := ValidatePattern(p); err != nil {
			t.Errorf("rejected %q: %v", p, err)
		}
	}
	for name, p := range bad {
		if _, err := NormalizePolicy([]string{p}); err == nil {
			t.Errorf("NormalizePolicy %s: accepted %q", name, p)
		}
	}
}

func TestNormalizePolicy(t *testing.T) {
	rules, err := NormalizePolicy([]string{"src/**"})
	if err != nil || !reflect.DeepEqual(rules, Rules{"src/"}) {
		t.Fatalf("src/**: %v %v", rules, err)
	}
	for _, bad := range []string{"src/*.go", "src/**/more", "dir/f:s", "**", "src/**/"} {
		_, err := NormalizePolicy([]string{bad})
		if err == nil {
			t.Errorf("accepted %q", bad)
			continue
		}
		if strings.Contains(err.Error(), bad) {
			t.Errorf("error echoes pattern %q: %v", bad, err)
		}
	}
}

func TestNormalizeAndAllowsMatchF18Golden(t *testing.T) {
	cases := []struct {
		rule, path string
		wantRules  Rules
		wantErr    bool
		wantAllows bool
	}{
		{"src/**", "src/a.go", Rules{"src/"}, false, true},
		{"./src/**", "src/x/y", Rules{"src/"}, false, true},
		{"src/", "src/", Rules{"src/"}, false, true},
		{"src/", "src", Rules{"src/"}, false, false},
		{"src", "src", Rules{"src"}, false, true},
		{"src", "src/a.go", Rules{"src"}, false, false},
		{"./src", "src/a.go", Rules{"src"}, false, false},
		{".", "x", Rules{"./"}, false, true},
		{"./", "x", Rules{"./"}, false, true},
		{"./**", "", nil, true, false},
		{"**", "", nil, true, false},
		{"src/**/", "", nil, true, false},
		{"src/***", "", nil, true, false},
		{"src/**/**", "", nil, true, false},
		{"src/a/../b", "", nil, true, false},
		{"a:b", "", nil, true, false},
		{"C:x", "", nil, true, false},
		{"c:/x", "", nil, true, false},
		{"src//a.go", "src/a.go", Rules{"src/a.go"}, false, true},
		{"src/./a.go", "src/a.go", Rules{"src/a.go"}, false, true},
		{"Src/", "src/a.go", Rules{"Src/"}, false, false},
		{"src/", "Src/a.go", Rules{"src/"}, false, false},
		{"src/", "src\\a.go", Rules{"src/"}, false, false},
		{"zażółć/", "zażółć/x", Rules{"zażółć/"}, false, true},
		{"zażółć/", "zaz/x", Rules{"zażółć/"}, false, false},
		{"dir/file:stream", "dir/file:stream", Rules{"dir/file:stream"}, false, true},
		{"..a/", "..a/x", Rules{"..a/"}, false, true},
		{"a/..b", "a/..b", Rules{"a/..b"}, false, true},
		{"...", "...", Rules{"..."}, false, true},
		{"src/ ", "src/ ", Rules{"src/ "}, false, true},
		{"src/", "src2/c.go", Rules{"src/"}, false, false},
	}
	for _, c := range cases {
		rules, err := Normalize([]string{c.rule})
		if (err != nil) != c.wantErr {
			t.Errorf("%q: err = %v, wantErr %v", c.rule, err, c.wantErr)
			continue
		}
		if c.wantErr {
			continue
		}
		if !reflect.DeepEqual(rules, c.wantRules) {
			t.Errorf("%q: rules = %v, want %v", c.rule, rules, c.wantRules)
		}
		if got := rules.Allows(c.path); got != c.wantAllows {
			t.Errorf("%q allows %q = %v, want %v", c.rule, c.path, got, c.wantAllows)
		}
	}
}
