package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// roadmap: REL1-AC11
func TestReleaseTags(t *testing.T) {
	for tag, want := range map[string]string{
		"v0.1.0-alpha.1":    "version=0.1.0-alpha.1\nprerelease=true\n",
		"v1.0.0-rc.2":       "version=1.0.0-rc.2\nprerelease=true\n",
		"v1.0.0-x-y.7z.0":   "version=1.0.0-x-y.7z.0\nprerelease=true\n",
		"v1.2.3":            "version=1.2.3\nprerelease=false\n",
		"v10.20.30":         "version=10.20.30\nprerelease=false\n",
		"v0.1.0-0":          "version=0.1.0-0\nprerelease=true\n",
		"v1.0.0-alpha-01.a": "version=1.0.0-alpha-01.a\nprerelease=true\n",
	} {
		var out bytes.Buffer
		if err := run(&out, []string{"check-tag", tag}); err != nil {
			t.Errorf("%s: %v", tag, err)
		} else if out.String() != want {
			t.Errorf("%s: printed %q, want %q", tag, out.String(), want)
		}
	}
}

// roadmap: REL1-AC11
func TestOtherTagsAreRefused(t *testing.T) {
	for name, tag := range map[string]string{
		"empty":                       "",
		"no v":                        "1.2.3",
		"capital v":                   "V1.2.3",
		"only v":                      "v",
		"major only":                  "v1",
		"no patch":                    "v1.2",
		"four numbers":                "v1.2.3.4",
		"leading zero":                "v01.2.3",
		"leading zero in pre-release": "v1.2.3-alpha.01",
		"empty pre-release":           "v1.2.3-",
		"empty pre-release part":      "v1.2.3-alpha..1",
		"build metadata":              "v1.2.3+build.5",
		"word":                        "vnext",
		"trailing newline":            "v1.2.3\n",
		"second line":                 "v1.2.3\nprerelease=false",
		"space":                       "v1.2.3 ",
		"path":                        "v1.2.3-a/../b",
		"command substitution":        "v1.2.3-$(id)",
		"linker flag":                 "v1.2.3 -X main.x=y",
		"non-ASCII digit":             "v1.2.\u0663",
		"too long":                    "v1.2.3-" + strings.Repeat("a", 100),
	} {
		t.Run(name, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "dist")
			for _, args := range [][]string{{"check-tag", tag}, {"notes", tag}, {"build", tag, output}} {
				var out bytes.Buffer
				err := run(&out, args)
				if err == nil || !strings.Contains(err.Error(), "is not a release tag") {
					t.Errorf("%s: error = %v, want a refused tag", args[0], err)
				}
				if out.Len() != 0 {
					t.Errorf("%s: printed %q", args[0], out.String())
				}
			}
			if _, err := os.Stat(output); !os.IsNotExist(err) {
				t.Errorf("build touched the output directory: %v", err)
			}
		})
	}
}

func TestWrongArgumentsAreAUsageError(t *testing.T) {
	for _, args := range [][]string{nil, {"build"}, {"build", "v1.2.3"}, {"publish", "v1.2.3"}, {"check-tag", "v1.2.3", "extra"}} {
		if err := run(&bytes.Buffer{}, args); err != errUsage { //nolint:errorlint // returned as it is
			t.Errorf("%q: error = %v, want the usage", args, err)
		}
	}
}

// roadmap: REL1-AC13
func TestOnlyTheGoVersionOfGoModBuildsARelease(t *testing.T) {
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "go.mod"), []byte("module example\n\ngo 1.26.12\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkToolchain(source, "go1.26.12"); err != nil {
		t.Errorf("the version of go.mod: %v", err)
	}
	for _, running := range []string{"go1.26.13", "go1.27.5", "devel go1.27"} {
		if err := checkToolchain(source, running); err == nil || !strings.Contains(err.Error(), "GOTOOLCHAIN=go1.26.12") {
			t.Errorf("%s: error = %v, want one that names the version to use", running, err)
		}
	}
}
