package gitstate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Neuvelia/tarmind/internal/gitlocate"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

func workspaceKind(t *testing.T, path string) WorkspaceKind {
	t.Helper()
	_, err := CanonicalWorkspace(context.Background(), path)
	var werr *WorkspaceError
	if !errors.As(err, &werr) {
		t.Fatalf("want *WorkspaceError, got %v", err)
	}
	return werr.Kind
}

func TestCanonicalWorkspaceClassifiesEveryRefusal(t *testing.T) {
	testenv.RequireExecutable(t, "/usr/bin/git")
	committed := repo(t)
	empty := t.TempDir()
	runGit(t, empty, "init", "-q")
	bare := t.TempDir()
	runGit(t, bare, "init", "-q", "--bare")
	file := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		path string
		want WorkspaceKind
	}{
		"missing":      {filepath.Join(t.TempDir(), "absent"), WorkspaceMissing},
		"plain folder": {t.TempDir(), WorkspaceNotGit},
		"bare":         {bare, WorkspaceNotGit},
		"a file":       {file, WorkspaceNotGit},
		"subfolder":    {filepath.Join(committed, "dir"), WorkspaceNotRoot},
		"no commit":    {empty, WorkspaceNoCommit},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := workspaceKind(t, c.path); got != c.want {
				t.Fatalf("kind %q, want %q", got, c.want)
			}
		})
	}
}

func TestCanonicalWorkspaceUnreadableFolderIsNotAccessible(t *testing.T) {
	testenv.RequireUnixPermissions(t)
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}
	d := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(d, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(d, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(d, 0o700) })
	if got := workspaceKind(t, d); got != WorkspaceNotAccessible {
		t.Fatalf("kind %q", got)
	}
}

func TestCanonicalWorkspaceReportsUnavailableGit(t *testing.T) {
	d := t.TempDir()
	previous := resolveGit
	resolveGit = func() (string, error) { return "", gitlocate.ErrGitNotFound }
	t.Cleanup(func() { resolveGit = previous })
	if got := workspaceKind(t, d); got != WorkspaceGitUnavailable {
		t.Fatalf("kind %q", got)
	}
}

func TestCanonicalWorkspaceAcceptsAndKeepsRelativeError(t *testing.T) {
	testenv.RequireExecutable(t, "/usr/bin/git")
	d := repo(t)
	root, err := CanonicalWorkspace(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(d)
	if root != want {
		t.Fatalf("root %q want %q", root, want)
	}
	_, err = CanonicalWorkspace(context.Background(), "relative/dir")
	var werr *WorkspaceError
	if err == nil || errors.As(err, &werr) {
		t.Fatalf("relative path must keep its untyped error, got %v", err)
	}
}

func TestWorkspaceErrorTextNamesNoPath(t *testing.T) {
	d := filepath.Join(t.TempDir(), "marker-secret-folder")
	_, err := CanonicalWorkspace(context.Background(), d)
	if err == nil {
		t.Fatal("missing folder accepted")
	}
	if got := err.Error(); got != "git scope: workspace must exist and be accessible" {
		t.Fatalf("message %q", got)
	}
}

func workspaceRefusal(t *testing.T, path string) *WorkspaceError {
	t.Helper()
	_, err := CanonicalWorkspace(context.Background(), path)
	var werr *WorkspaceError
	if !errors.As(err, &werr) {
		t.Fatalf("want *WorkspaceError, got %v", err)
	}
	return werr
}

// roadmap: F2.13-AC2
func TestNotRootRefusalNamesOnlyTheRootFolder(t *testing.T) {
	testenv.RequireExecutable(t, "/usr/bin/git")
	committed := repo(t)
	refusal := workspaceRefusal(t, filepath.Join(committed, "dir"))
	if refusal.Kind != WorkspaceNotRoot || refusal.RootName != filepath.Base(committed) {
		t.Fatalf("kind %q root name %q, want %q", refusal.Kind, refusal.RootName, filepath.Base(committed))
	}
	if got := refusal.Error(); got != "git scope: workspace must equal the Git worktree root" {
		t.Fatalf("message %q", got)
	}
}

func TestOtherRefusalsCarryNoRootName(t *testing.T) {
	testenv.RequireExecutable(t, "/usr/bin/git")
	if name := workspaceRefusal(t, t.TempDir()).RootName; name != "" {
		t.Fatalf("plain folder root name %q", name)
	}
	if name := workspaceRefusal(t, filepath.Join(t.TempDir(), "absent")).RootName; name != "" {
		t.Fatalf("missing folder root name %q", name)
	}
}
