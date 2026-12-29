package archtest

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
)

// oldName matches the working name the product had before ADR-0092. It is
// written in two parts so that this file does not match itself.
var oldName = regexp.MustCompile("(?i)agent" + "[-_ ]?plane")

// oldNameRecords are the files that keep the old name: records of what was
// decided, run or measured under it, and the texts that describe the rename.
// Validation records are listed one by one: a validation not run yet must name
// the command that exists.
// ci.yml is listed only until an owner changes the macOS package job (#500).
var oldNameRecords = regexp.MustCompile(`^(\.github/workflows/ci\.yml$|docs/adr/(00[0-8]\d|009[0-3])-|docs/adr/README\.md$|docs/validation/(F1\.2-codex-smoke|F1\.7-real-codex-demo|F2\.14-desktop-agents|F2\.8b-codex-diff-demo|F3\.1-codex-worktree-spike|F3\.1-real-codex-demo|REL1-macos-dmg)\.md$|docs/audits/|docs/roadmap/audit/|docs/superpowers/|docs/reference/full-roadmap-features\.md$|docs/features/REL1-release-engineering\.md$|experiments/run-log\.csv$|experiments/spikes/)`)

// repositoryAddress is the GitHub address until the owner renames the repository.
var repositoryAddress = regexp.MustCompile(`(?i)github\.com/neuvelia/agent` + `-plane`)

// oldStoreRule is the one line of .gitignore with the old name: it keeps run
// logs of stores made before the rename out of a commit.
var oldStoreRule = []byte(".agent" + "plane/")

// The old name must not come back (ADR-0092): it would name a command, a
// variable or a directory that does not exist.
func TestOldProductNameIsGone(t *testing.T) {
	root := filepath.Join("..", "..")
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		t.Skip("not a Git checkout: the tracked files are unknown")
	}
	list := exec.CommandContext(t.Context(), "git", "ls-files", "-z")
	list.Dir = root
	tracked, err := list.Output()
	if err != nil {
		t.Fatalf("list the tracked files: %v", err)
	}
	for name := range bytes.SplitSeq(bytes.TrimRight(tracked, "\x00"), []byte{0}) {
		if path := string(name); !oldNameRecords.MatchString(path) {
			checkOldName(t, root, path)
		}
	}
}

func checkOldName(t *testing.T, root, path string) {
	t.Helper()
	if oldName.MatchString(path) {
		t.Errorf("%s: the path has the old product name; use tarmind (ADR-0092)", path)
	}
	content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
	if os.IsNotExist(err) {
		return // deleted in the working tree, not yet in the index
	}
	if err != nil {
		t.Errorf("%s: %v", path, err)
		return
	}
	for i, line := range bytes.Split(content, []byte("\n")) {
		if path == ".gitignore" && bytes.Equal(bytes.TrimSpace(line), oldStoreRule) {
			continue
		}
		if oldName.Match(repositoryAddress.ReplaceAll(line, nil)) {
			t.Errorf("%s:%d: the old product name; use Tarmind or tarmind (ADR-0092)", path, i+1)
		}
	}
}
