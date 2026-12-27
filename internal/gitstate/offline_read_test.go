//go:build darwin || linux

package gitstate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// incomplete turns dir, whose Git directory is gitDir, into a partial clone
// with a configured remote and removes the object rev names. Starting the
// remote's transport would create the returned marker.
func incomplete(t *testing.T, dir, gitDir, rev string) string {
	t.Helper()
	marker := filepath.Join(t.TempDir(), "started")
	result, err := Run(context.Background(), dir, RunOptions{}, "--git-dir="+gitDir, "rev-parse", "--verify", rev)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(string(result.Stdout))
	for _, kv := range [][2]string{
		{"core.repositoryformatversion", "1"},
		{"extensions.partialclone", "origin"},
		{"remote.origin.promisor", "true"},
		{"remote.origin.url", "ssh://host.invalid/r"},
		{"core.sshCommand", "touch " + marker + "; false"},
	} {
		runGit(t, dir, "--git-dir="+gitDir, "config", kv[0], kv[1])
	}
	if err := os.Remove(filepath.Join(gitDir, "objects", id[:2], id[2:])); err != nil {
		t.Fatal(err)
	}
	// A newer mtime makes status read the content again.
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "a.txt"), future, future); err != nil {
		t.Fatal(err)
	}
	return marker
}

func plainLayout(t *testing.T, rev string) (string, string) {
	t.Helper()
	dir := repo(t)
	return dir, incomplete(t, dir, filepath.Join(dir, ".git"), rev)
}

// folderLayout is a folder of another repository that holds a repository's
// Git files directly, with itself as the worktree.
func folderLayout(t *testing.T, rev string) (string, string) {
	t.Helper()
	outer, inner := repo(t), repo(t)
	dir := filepath.Join(outer, "sub")
	if err := os.Rename(filepath.Join(inner, ".git"), dir); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "a.txt", "base")
	runGit(t, dir, "--git-dir=.", "config", "core.bare", "false")
	runGit(t, dir, "--git-dir=.", "config", "core.worktree", ".")
	return dir, incomplete(t, dir, dir, rev)
}

func TestReadingStateNeverFetches(t *testing.T) {
	layouts := map[string]func(*testing.T, string) (string, string){"repository": plainLayout, "folder of another": folderLayout}
	reads := map[string]func(context.Context, string) error{
		"count": func(ctx context.Context, dir string) error {
			_, err := CountWorkingTree(ctx, dir)
			return err
		},
		"capture": func(ctx context.Context, dir string) error {
			_, err := Capture(ctx, dir)
			return err
		},
		"snapshot": func(ctx context.Context, dir string) error {
			_, err := SnapshotNow(ctx, dir)
			return err
		},
	}
	for layout, build := range layouts {
		for _, rev := range []string{"HEAD^{commit}", "HEAD^{tree}"} {
			for name, read := range reads {
				t.Run(layout+"/"+rev+"/"+name, func(t *testing.T) {
					dir, marker := build(t, rev)
					_ = read(context.Background(), dir)
					if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("the remote transport started: %v", err)
					}
				})
			}
		}
	}
}

func TestCountWorkingTreeReportsMissingObjectsAsUnknown(t *testing.T) {
	dir, _ := plainLayout(t, "HEAD^{tree}")
	_, err := CountWorkingTree(context.Background(), dir)
	if got := countReason(t, err); got != CountFailed {
		t.Fatalf("reason %q, want git_failed", got)
	}
}

// Only a .git directory or file makes a repository.
func TestAFolderHoldingGitFilesIsNotARepository(t *testing.T) {
	dir, _ := folderLayout(t, "HEAD^{tree}")
	_, err := CountWorkingTree(context.Background(), dir)
	if got := countReason(t, err); got != CountNotRepository {
		t.Fatalf("reason %q, want not_a_repository", got)
	}
}

func TestLinkedWorktreesAndSubmodulesAreStillRead(t *testing.T) {
	source, dir := repo(t), repo(t)
	linked := filepath.Join(t.TempDir(), "linked")
	runGit(t, dir, "worktree", "add", "-q", "--detach", linked)
	runGit(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", "-q", source, "mod")
	for _, root := range []string{linked, filepath.Join(dir, "mod")} {
		if _, err := CountWorkingTree(context.Background(), root); err != nil {
			t.Errorf("%s: %v", root, err)
		}
	}
}
