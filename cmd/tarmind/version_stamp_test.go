package main

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// versionOf builds the CLI with the given extra `go build` arguments and
// returns what its `version` command prints.
func versionOf(t *testing.T, buildArgs ...string) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "tarmind"+executableSuffix())
	args := append([]string{"build", "-trimpath"}, buildArgs...)
	build := exec.Command("go", append(args, "-o", binary, ".")...)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, output)
	}
	output, err := exec.Command(binary, "version").Output()
	if err != nil {
		t.Fatalf("version: %v", err)
	}
	return string(output)
}

// The desktop package stamps its sidecar with the app's version at link time;
// the packaged app compares the two before it starts the sidecar (REL1
// requirement 7). A build without stamping keeps reporting 0.0.0-dev.
// Commit and date are printed only when stamped, each on its own; the first line
// is always the bare version.
// roadmap: REL1-AC4
// roadmap: REL1-AC10
func TestVersionIsStampedAtLinkTime(t *testing.T) {
	t.Parallel()
	const variable = "-X github.com/Neuvelia/tarmind/internal/version."
	for name, test := range map[string]struct {
		args []string
		want string
	}{
		"no stamp":     {nil, "0.0.0-dev\n"},
		"version only": {[]string{"-ldflags", variable + "current=9.8.7-stamp"}, "9.8.7-stamp\n"},
		"empty values": {[]string{"-ldflags", variable + "current= " + variable + "commit= " + variable + "date="}, "0.0.0-dev\n"},
		"no date":      {[]string{"-ldflags", variable + "current=9.8.7 " + variable + "commit=abc"}, "9.8.7\ncommit: abc\n"},
		"no commit":    {[]string{"-ldflags", variable + "current=9.8.7 " + variable + "date=2026-01-02T03:04:05Z"}, "9.8.7\ndate: 2026-01-02T03:04:05Z\n"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := versionOf(t, test.args...); got != test.want {
				t.Fatalf("version = %q, want %q", got, test.want)
			}
		})
	}
}
