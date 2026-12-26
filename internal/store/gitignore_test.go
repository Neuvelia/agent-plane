package store

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func requireFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Errorf("%s = %q, %v; want %q", path, got, err, want)
	}
}

func requireAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s exists: %v", path, err)
	}
}

// The rule: Git never offers a run store that this build created.
func TestGitDoesNotOfferANewStore(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	root := t.TempDir()
	run := func(args ...string) string {
		cmd := exec.Command(git, append([]string{"-C", root}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return string(out)
	}
	run("init", "-q")
	s := Store{Dir: filepath.Join(root, ".agentplane", "runs")}
	write(t, s, runA, started(runA, time.Now().UTC()))
	if out := run("status", "--porcelain", "--untracked-files=all"); out != "" {
		t.Errorf("git offers store files:\n%s", out)
	}
}

func TestNewStoreIgnoreFileGoesToTheDirectoryCreatedForIt(t *testing.T) {
	for name, c := range map[string]struct {
		existing, dir, want string
		absent              []string
	}{
		"new .agentplane":      {dir: ".agentplane/runs", want: ".agentplane", absent: []string{".agentplane/runs/.gitignore"}},
		"existing .agentplane": {existing: ".agentplane", dir: ".agentplane/runs", want: ".agentplane/runs", absent: []string{".agentplane/.gitignore"}},
		"custom directory":     {dir: "history", want: "history", absent: []string{".gitignore"}},
		"nested custom":        {dir: "out/history", want: "out/history", absent: []string{"out/.gitignore", ".gitignore"}},
	} {
		for entry, create := range map[string]func(Store) error{
			"check": Store.Check,
			"write": func(s Store) error { write(t, s, runA, started(runA, time.Now().UTC())); return nil },
		} {
			t.Run(name+"/"+entry, func(t *testing.T) {
				root := t.TempDir()
				if c.existing != "" {
					if err := os.MkdirAll(filepath.Join(root, c.existing), 0o700); err != nil {
						t.Fatal(err)
					}
				}
				if err := create(Store{Dir: filepath.Join(root, filepath.FromSlash(c.dir))}); err != nil {
					t.Fatal(err)
				}
				requireFile(t, filepath.Join(root, filepath.FromSlash(c.want), ".gitignore"), "*\n")
				for _, path := range c.absent {
					requireAbsent(t, filepath.Join(root, filepath.FromSlash(path)))
				}
			})
		}
	}
}

// A directory that already exists may hold the user's own files, so nothing is
// added to it.
func TestExistingDirectoryGetsNoIgnoreFile(t *testing.T) {
	dir := t.TempDir()
	s := Store{Dir: dir}
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
	write(t, s, runA, started(runA, time.Now().UTC()))
	requireAbsent(t, filepath.Join(dir, ".gitignore"))
}

func TestExistingIgnoreFileIsKeptAndTheStoreStaysUsable(t *testing.T) {
	root := t.TempDir()
	s := Store{Dir: filepath.Join(root, "history")}
	now := time.Now().UTC()
	write(t, s, runA, started(runA, now), finished(runA, 2, "succeeded", now))
	ignore := filepath.Join(s.Dir, ".gitignore")
	if err := os.WriteFile(ignore, []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
	requireFile(t, ignore, "mine\n")
	list, err := s.List()
	if err != nil || len(list) != 1 || list[0].RunID != runA {
		t.Errorf("list = %+v, %v", list, err)
	}
	if _, err := s.PlanPrune(context.Background(), now); err != nil {
		t.Errorf("plan prune: %v", err)
	}
}
