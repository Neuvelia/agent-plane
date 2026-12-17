//go:build darwin || linux

package gitstate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// roadmap: F2.5e-AC1
func TestCountWorkingTreeNeverRunsAFilterDriver(t *testing.T) {
	dir := repo(t)
	marker := filepath.Join(t.TempDir(), "marker")
	runGit(t, dir, "config", "filter.x.clean", "sh -c 'echo ran > "+marker+"; cat'")
	write(t, dir, ".git/info/attributes", "* filter=x\n")
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "a.txt"), future, future); err != nil {
		t.Fatal(err)
	}
	_, err := CountWorkingTree(context.Background(), dir)
	if got := countReason(t, err); got != CountFilterDriver {
		t.Fatalf("reason %q, want filter_driver", got)
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("the clean filter ran")
	}
}

func TestCountWorkingTreeCountsAMergeConflictOnce(t *testing.T) {
	dir := repo(t)
	runGit(t, dir, "checkout", "-q", "-b", "other")
	write(t, dir, "a.txt", "other")
	runGit(t, dir, "-c", "user.name=T", "-c", "user.email=t@example.invalid", "commit", "-qam", "other")
	runGit(t, dir, "checkout", "-q", "-")
	write(t, dir, "a.txt", "main")
	runGit(t, dir, "-c", "user.name=T", "-c", "user.email=t@example.invalid", "commit", "-qam", "main")
	// The merge conflicts; git exits non-zero, which runGit reports, so ignore it.
	_ = tryGit(dir, "-c", "user.name=T", "-c", "user.email=t@example.invalid", "merge", "other")
	got, err := CountWorkingTree(context.Background(), dir)
	if err != nil || got != (WorkingTreeCount{Modified: 1}) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestCountWorkingTreeSubmodules(t *testing.T) {
	sub := repo(t)
	dir := repo(t)
	runGit(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", "-q", sub, "mod")
	runGit(t, dir, "-c", "user.name=T", "-c", "user.email=t@example.invalid", "commit", "-qm", "add submodule")
	modDir := filepath.Join(dir, "mod")
	write(t, modDir, "a.txt", "dirty inside submodule")
	write(t, modDir, "untracked.txt", "x")
	got, err := CountWorkingTree(context.Background(), dir)
	if err != nil || got != (WorkingTreeCount{}) {
		t.Fatalf("dirty submodule content must not count: %+v, %v", got, err)
	}
	runGit(t, modDir, "-c", "user.name=T", "-c", "user.email=t@example.invalid", "commit", "-qam", "move")
	got, err = CountWorkingTree(context.Background(), dir)
	if err != nil || got != (WorkingTreeCount{Modified: 1}) {
		t.Fatalf("moved gitlink must count once: %+v, %v", got, err)
	}
}

func tryGit(dir string, args ...string) error {
	c := exec.Command("/usr/bin/git", args...)
	c.Dir = dir
	c.Env = []string{"PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
	return c.Run()
}
