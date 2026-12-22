package gitlocate

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// execInfo is a regular file with the execute bits set on every host; the
// permission bits of a real file on Windows carry no execute bit.
type execInfo struct{ os.FileInfo }

func (execInfo) Mode() os.FileMode { return 0o755 }

func fakeStat(present ...string) func(string) (os.FileInfo, error) {
	return func(p string) (os.FileInfo, error) {
		for _, w := range present {
			if p == w {
				info, err := os.Stat(os.Args[0])
				return execInfo{info}, err
			}
		}
		return nil, os.ErrNotExist
	}
}

func noLink(string) (string, error) { return "", os.ErrNotExist }

func lookTo(path string) func(string) (string, error) {
	return func(string) (string, error) { return path, nil }
}

// The Darwin fixtures are POSIX locations compared by string equality: Check
// takes GOOS as an injected seam and reads no real filesystem, so these tests
// run on every host. Resolve additionally requires a path that is absolute on
// the host (filepath.IsAbs), which a POSIX path is not on Windows, so the
// guard is exercised through Check.
func TestDarwinShimWithoutDeveloperToolsIsRefused(t *testing.T) {
	l := Locator{GOOS: "darwin", Stat: fakeStat(), Readlink: noLink}
	if err := l.Check(DarwinGitShim); !errors.Is(err, ErrDeveloperToolsMissing) {
		t.Fatalf("got %v", err)
	}
}

// Resolve wires LookPath to the guard; the POSIX shim path is only absolute on
// POSIX hosts.
func TestResolveAppliesDarwinShimGuard(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("/usr/bin/git is not an absolute path on Windows; the guard itself is covered by Check on every host")
	}
	l := Locator{GOOS: "darwin", LookPath: lookTo(DarwinGitShim), Stat: fakeStat(), Readlink: noLink}
	if _, err := l.Resolve(); !errors.Is(err, ErrDeveloperToolsMissing) {
		t.Fatalf("got %v", err)
	}
}

func TestDarwinShimWithDeveloperToolsIsAccepted(t *testing.T) {
	for name, l := range map[string]Locator{
		"command line tools": {Stat: fakeStat(DarwinCLTGit), Readlink: noLink},
		"xcode-select target": {Stat: fakeStat("/Xcode-beta/Contents/Developer/usr/bin/git"), Readlink: func(p string) (string, error) {
			if p != DarwinSelectLink {
				t.Errorf("readlink %q", p)
			}
			return "/Xcode-beta/Contents/Developer", nil
		}},
	} {
		t.Run(name, func(t *testing.T) {
			l.GOOS = "darwin"
			if err := l.Check(DarwinGitShim); err != nil {
				t.Fatalf("got %v", err)
			}
		})
	}
}

// Resolve returns the located path unchanged when the guard accepts it, on
// every host (the path is built with filepath so it is absolute everywhere).
func TestResolveReturnsAcceptedPath(t *testing.T) {
	p := filepath.Join(t.TempDir(), "git")
	got, err := Locator{GOOS: "darwin", LookPath: lookTo(p), Stat: fakeStat(), Readlink: noLink}.Resolve()
	if err != nil || got != p {
		t.Fatalf("got %q %v, want %q", got, err, p)
	}
}

func TestNonShimGitOnDarwinIsNotGuarded(t *testing.T) {
	l := Locator{GOOS: "darwin", Stat: fakeStat(), Readlink: noLink}
	if err := l.Check("/opt/homebrew/bin/git"); err != nil {
		t.Fatal(err)
	}
}

func TestResolveRefusesCurrentDirectoryGit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell script")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	prev, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(prev); err != nil {
			t.Error(err)
		}
	})
	t.Setenv("PATH", ".")
	_, err = ResolveGit()
	if !errors.Is(err, ErrGitNotFound) || !strings.Contains(err.Error(), "relative or current-directory git") {
		t.Fatalf("got %v", err)
	}
}

func TestResolveRefusesNonAbsoluteResult(t *testing.T) {
	if _, err := (Locator{LookPath: lookTo("bin/git")}).Resolve(); !errors.Is(err, ErrGitNotFound) {
		t.Fatalf("got %v", err)
	}
}
