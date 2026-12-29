package gitstate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/gitlocate"
)

// anyGit runs the Git on PATH, so these tests run on every system.
// core.longpaths lets Git for Windows stage the long fixture; other systems
// ignore it.
func anyGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	gitPath, err := gitlocate.ResolveGit()
	if err != nil {
		t.Skipf("no git: %v", err)
	}
	base := []string{"-c", "core.longpaths=true", "-c", "user.name=Test", "-c", "user.email=test@example.invalid"}
	cmd := exec.Command(gitPath, append(base, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func anyRepo(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	anyGit(t, dir, "init", "-q")
	write(t, dir, "a.txt", "base")
	anyGit(t, dir, "add", ".")
	anyGit(t, dir, "commit", "-qm", "base")
	return dir
}

// overlong is a slash-separated path longer than the Windows MAX_PATH of 260.
func overlong(name string) string {
	seg := strings.Repeat("d", 100)
	return strings.Join([]string{seg, seg, seg, name}, "/")
}

// Issue #324 (F1.8).
func TestCaptureAndChangedSeeOverlongPaths(t *testing.T) {
	ctx := context.Background()
	dir := anyRepo(t)
	write(t, dir, overlong("existing.txt"), "before")
	baseline, err := Capture(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, overlong("existing.txt"), "after")
	write(t, dir, overlong("created.txt"), "new")
	got, err := Changed(ctx, baseline)
	want := []string{overlong("created.txt"), overlong("existing.txt")}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, %v; want %v", got, err, want)
	}
}

// Issue #324 (F2.5e).
func TestCountWorkingTreeSeesOverlongPaths(t *testing.T) {
	dir := anyRepo(t)
	write(t, dir, overlong("tracked.txt"), "committed")
	anyGit(t, dir, "add", ".")
	anyGit(t, dir, "commit", "-qm", "long")
	write(t, dir, overlong("untracked.txt"), "new")
	got, err := CountWorkingTree(context.Background(), dir)
	if err != nil || got != (WorkingTreeCount{Untracked: 1}) {
		t.Fatalf("got %+v, %v", got, err)
	}
}
