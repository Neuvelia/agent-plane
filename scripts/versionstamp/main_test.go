package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const (
	commitEpoch = "1700000000"
	commitDate  = "2023-11-14T22:13:20Z"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(checkoutEnv(os.Environ()), "GIT_AUTHOR_DATE="+commitEpoch+" +0530", "GIT_COMMITTER_DATE="+commitEpoch+" +0530")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// newRepo returns a clean checkout of one commit with its ID.
func newRepo(t *testing.T) (dir, commit string) {
	t.Helper()
	dir = t.TempDir()
	git(t, dir, "init", "-q")
	git(t, dir, "config", "user.name", "Test User")
	git(t, dir, "config", "user.email", "test@example.invalid")
	git(t, dir, "config", "commit.gpgsign", "false")
	writeFile(t, dir, "tracked", "committed")
	writeFile(t, dir, ".gitignore", "ignored\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-qm", "base")
	return dir, git(t, dir, "rev-parse", "HEAD")
}

func stampOf(t *testing.T, dir, sourceDateEpoch string) string {
	t.Helper()
	var out bytes.Buffer
	if err := run(&out, dir, []string{"1.2.3"}, sourceDateEpoch); err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out.String())
}

func flagsFor(commit, date string) string {
	return stamp{version: "1.2.3", commit: commit, date: date}.ldflags()
}

// roadmap: REL1-AC10
func TestCleanCheckoutIsStampedWithCommitAndItsDate(t *testing.T) {
	local := time.Local
	time.Local = time.FixedZone("elsewhere", 9*60*60) // also on a machine in UTC the date must be converted
	t.Cleanup(func() { time.Local = local })
	dir, commit := newRepo(t)
	writeFile(t, dir, "ignored", "build output")
	if got, want := stampOf(t, dir, ""), flagsFor(commit, commitDate); got != want {
		t.Fatalf("flags = %q, want %q", got, want)
	}
}

// roadmap: REL1-AC10
func TestSourceDateEpochReplacesTheCommitDate(t *testing.T) {
	dir, commit := newRepo(t)
	if got, want := stampOf(t, dir, "0"), flagsFor(commit, "1970-01-01T00:00:00Z"); got != want {
		t.Fatalf("flags = %q, want %q", got, want)
	}
}

// roadmap: REL1-AC10
func TestChangedWorkTreeIsMarkedDirty(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, dir string){
		"modified": func(t *testing.T, dir string) { writeFile(t, dir, "tracked", "changed") },
		"staged": func(t *testing.T, dir string) {
			writeFile(t, dir, "tracked", "changed")
			git(t, dir, "add", "tracked")
		},
		"untracked": func(t *testing.T, dir string) {
			git(t, dir, "config", "status.showUntrackedFiles", "no")
			writeFile(t, dir, "new.go", "package new")
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir, commit := newRepo(t)
			change(t, dir)
			if got, want := stampOf(t, dir, ""), flagsFor(commit+"-dirty", commitDate); got != want {
				t.Fatalf("flags = %q, want %q", got, want)
			}
		})
	}
}

// An unpacked source archive inside some other repository must not take over
// that repository's commit.
func TestSourcesWithoutTheirOwnCheckoutGetOnlyTheVersion(t *testing.T) {
	outer, _ := newRepo(t)
	dir := filepath.Join(outer, "archive")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, want := stampOf(t, dir, ""), flagsFor("", ""); got != want {
		t.Fatalf("flags = %q, want %q", got, want)
	}
}

func TestGitHookEnvironmentDoesNotChangeTheCommit(t *testing.T) {
	dir, commit := newRepo(t)
	t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "elsewhere"))
	if got, want := stampOf(t, dir, ""), flagsFor(commit, commitDate); got != want {
		t.Fatalf("flags = %q, want %q", got, want)
	}
}

func TestInvalidInputPrintsNoFlags(t *testing.T) {
	clean, _ := newRepo(t)
	unborn := t.TempDir()
	git(t, unborn, "init", "-q")
	for name, test := range map[string]struct {
		dir   string
		args  []string
		epoch string
	}{
		"no version":         {clean, nil, ""},
		"empty version":      {clean, []string{""}, ""},
		"quoting in version": {clean, []string{"1.2.3 -X main.x=y"}, ""},
		"epoch not a number": {clean, []string{"1.2.3"}, "yesterday"},
		"negative epoch":     {clean, []string{"1.2.3"}, "-1"},
		"epoch out of range": {clean, []string{"1.2.3"}, "253402300800"},
		"no commit":          {unborn, []string{"1.2.3"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			if err := run(&out, test.dir, test.args, test.epoch); err == nil {
				t.Fatal("want an error")
			}
			if out.Len() != 0 {
				t.Fatalf("printed %q", out.String())
			}
		})
	}
}

// The linker ignores an -X flag that names no variable, so only a stamped
// binary shows that every name is right.
// roadmap: REL1-AC10
func TestStampedBinaryReportsEveryValue(t *testing.T) {
	dir, commit := newRepo(t)
	binary := filepath.Join(t.TempDir(), "tarmind")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	build := exec.Command("go", "build", "-trimpath", "-ldflags", stampOf(t, dir, ""), "-o", binary, "../../cmd/tarmind")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, output)
	}
	output, err := exec.Command(binary, "version").Output()
	if err != nil {
		t.Fatal(err)
	}
	if want := "1.2.3\ncommit: " + commit + "\ndate: " + commitDate + "\n"; string(output) != want {
		t.Fatalf("version = %q, want %q", output, want)
	}
}
