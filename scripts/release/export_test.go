package main

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// smallCheckout is a committed module with just enough to make a release.
func smallCheckout(t *testing.T) string {
	t.Helper()
	t.Setenv("SOURCE_DATE_EPOCH", "")
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"scripts/versionstamp/main.go": string(read(t, filepath.Join("..", "versionstamp", "main.go"))),
		"go.mod":                       "module github.com/Neuvelia/tarmind\n\ngo 1.26\n",
		"cmd/tarmind/main.go":          "package main\n\nfunc main() {}\n",
		"LICENSE":                      "committed license\n",
		"NOTICE":                       "notice\n",
		"THIRD_PARTY_NOTICES":          "others\n",
	})
	git(t, dir, "init", "-q")
	git(t, dir, "config", "core.autocrlf", "false")
	commitAll(t, dir)
	return dir
}

func commitAll(t *testing.T, dir string) {
	t.Helper()
	git(t, dir, "add", "-A")
	git(t, dir, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "release")
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// Files that `git status` does not show are not part of the commit and must not
// be part of the release.
//
// roadmap: REL1-AC13
func TestOnlyTheCommitIsReleased(t *testing.T) {
	dir := smallCheckout(t)
	git(t, dir, "update-index", "--skip-worktree", "LICENSE")
	writeFiles(t, dir, map[string]string{
		".git/info/exclude":    "cmd/tarmind/local.go\n",
		"cmd/tarmind/local.go": "this does not compile\n",
		"LICENSE":              "local license\n",
		".git/info/attributes": "NOTICE export-ignore\n",
	})
	if status := git(t, dir, "status", "--porcelain"); status != "" {
		t.Fatalf("the checkout must look clean, or the refusal is what is tested: %s", status)
	}
	output := filepath.Join(t.TempDir(), "dist")
	if err := build(io.Discard, dir, testVersion, output); err != nil {
		t.Fatal(err)
	}
	name := targets[0].archiveName(testVersion)
	members := readArchive(t, filepath.Join(output, name+".tar.gz"))
	for file, want := range map[string]string{"LICENSE": "committed license\n", "NOTICE": "notice\n"} {
		if got := string(members[name+"/"+file].content); got != want {
			t.Errorf("%s in the archive = %q, want %q", file, got, want)
		}
	}
}

// A replacement ref makes Git hand out another object under the ID of a
// committed one; the release must hold the committed bytes.
//
// roadmap: REL1-AC13
func TestReplacementRefsDoNotChangeTheRelease(t *testing.T) {
	dir := smallCheckout(t)
	other := filepath.Join(t.TempDir(), "other")
	if err := os.WriteFile(other, []byte("replaced license\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "replace", git(t, dir, "rev-parse", "HEAD:LICENSE"), git(t, dir, "hash-object", "-w", other))
	if status := git(t, dir, "status", "--porcelain"); status != "" {
		t.Fatalf("the checkout must look clean, or the refusal is what is tested: %s", status)
	}
	output := filepath.Join(t.TempDir(), "dist")
	if err := build(io.Discard, dir, testVersion, output); err != nil {
		t.Fatal(err)
	}
	name := targets[0].archiveName(testVersion)
	members := readArchive(t, filepath.Join(output, name+".tar.gz"))
	if got := string(members[name+"/LICENSE"].content); got != "committed license\n" {
		t.Errorf("LICENSE in the archive = %q, want the committed one", got)
	}
}

func TestCommittedLinkIsRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("making a link needs a privilege on Windows")
	}
	dir := smallCheckout(t)
	if err := os.Symlink("/etc/hosts", filepath.Join(dir, "cmd", "tarmind", "hosts")); err != nil {
		t.Fatal(err)
	}
	commitAll(t, dir)
	err := build(io.Discard, dir, testVersion, filepath.Join(t.TempDir(), "dist"))
	if err == nil || !strings.Contains(err.Error(), "cmd/tarmind/hosts is not a regular file") {
		t.Errorf("error = %v, want a refused link", err)
	}
}
