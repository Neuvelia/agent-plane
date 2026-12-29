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
// roadmap: REL1-AC4
func TestVersionIsStampedAtLinkTime(t *testing.T) {
	stamped := versionOf(t, "-ldflags", "-X github.com/Neuvelia/tarmind/internal/version.current=9.8.7-stamp")
	if stamped != "9.8.7-stamp\n" {
		t.Fatalf("stamped version = %q, want %q", stamped, "9.8.7-stamp\n")
	}
	if plain := versionOf(t); plain != "0.0.0-dev\n" {
		t.Fatalf("unstamped version = %q, want %q", plain, "0.0.0-dev\n")
	}
}

// A release build also stamps the commit and its date; the first line stays the
// bare version, which the desktop app reads.
// roadmap: REL1-AC9
func TestVersionPrintsTheStampedCommitAndDateAfterTheVersion(t *testing.T) {
	const pkg = "github.com/Neuvelia/tarmind/internal/version."
	got := versionOf(t, "-ldflags", "-X "+pkg+"current=1.2.3 -X "+pkg+"commit=abc123 -X "+pkg+"date=2026-01-02T03:04:05Z")
	want := "1.2.3\ncommit: abc123\nbuilt: 2026-01-02T03:04:05Z\n"
	if got != want {
		t.Fatalf("version = %q, want %q", got, want)
	}
}
