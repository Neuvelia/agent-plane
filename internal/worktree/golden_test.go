package worktree

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Neuvelia/tarmind/internal/gitlocate"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

const addsDone = `diff --git a/done b/done
new file mode 100644
--- /dev/null
+++ b/done
@@ -0,0 +1 @@
+secret-content
`

func goldenFixture(t *testing.T) (fixture, *Handle) {
	t.Helper()
	testenv.RequireDarwinOrLinux(t, "a golden proof")
	f := newFixture(t)
	h, err := f.mgr.Create(context.Background(), f.pre, "run", "node-golden")
	if err != nil {
		t.Fatal(err)
	}
	return f, h
}

func patchFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "golden.diff")
	writeFile(t, path, content)
	return path
}

// roadmap: F1.4c-AC4
func TestApplyPatchChangesOnlyTheFilesOfItsWorktree(t *testing.T) {
	f, h := goldenFixture(t)
	gitIn(t, f.src, "config", "apply.whitespace", "error-all") // must not decide what applies
	trailing := strings.Replace(addsDone, "+secret-content", "+secret-content  ", 1)
	if err := f.mgr.ApplyPatch(context.Background(), h, patchFile(t, trailing)); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(h.Path(), "done")); err != nil || string(data) != "secret-content  \n" {
		t.Fatalf("done = %q, %v", data, err)
	}
	if staged := gitIn(t, h.Path(), "diff", "--cached", "--name-only"); staged != "" {
		t.Fatalf("the patch was staged: %s", staged)
	}
	if status := gitIn(t, f.src, "status", "--porcelain"); status != "" {
		t.Fatalf("the source changed: %s", status)
	}
	if err := f.mgr.Remove(context.Background(), h); err != nil {
		t.Fatal(err)
	}
	if list := gitIn(t, f.src, "worktree", "list"); strings.Contains(list, "golden") {
		t.Fatalf("worktrees: %s", list)
	}
}

// roadmap: F1.4c-AC4
func TestApplyPatchRefusesWithoutShowingThePatch(t *testing.T) {
	f, h := goldenFixture(t)
	if err := os.Symlink(f.src, filepath.Join(h.Path(), "link")); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		patch string
		code  Code
	}{
		"missing":          {filepath.Join(t.TempDir(), "none.diff"), CodePatchFile},
		"relative":         {"golden.diff", CodePatchFile},
		"directory":        {t.TempDir(), CodePatchFile},
		"device":           {os.DevNull, CodePatchFile},
		"empty":            {patchFile(t, ""), CodePatch},
		"no diff":          {patchFile(t, "secret-content\n"), CodePatch},
		"other context":    {patchFile(t, "--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-secret-content\n+x\n"), CodePatch},
		"outside":          {patchFile(t, strings.ReplaceAll(addsDone, "b/done", "b/../outside")), CodePatch},
		"behind a symlink": {patchFile(t, strings.ReplaceAll(addsDone, "/done", "/link/done")), CodePatch},
		"git directory":    {patchFile(t, strings.ReplaceAll(addsDone, "/done", "/.git/done")), CodePatch},
	} {
		t.Run(name, func(t *testing.T) {
			err := wantCode(t, f.mgr.ApplyPatch(context.Background(), h, tc.patch), tc.code)
			if err.PatchRefusal() == "" || strings.Contains(err.Error(), "secret-content") {
				t.Fatalf("error %q, refusal %q", err, err.PatchRefusal())
			}
		})
	}
	if status := gitIn(t, f.src, "status", "--porcelain"); status != "" {
		t.Fatalf("the source changed: %s", status)
	}
}

func TestApplyPatchRefusesAnUnreadableFile(t *testing.T) {
	testenv.RequireNonRootUser(t, "root reads every file")
	f, h := goldenFixture(t)
	patch := patchFile(t, addsDone)
	if err := os.Chmod(patch, 0); err != nil {
		t.Fatal(err)
	}
	wantCode(t, f.mgr.ApplyPatch(context.Background(), h, patch), CodePatchFile)
}

func TestApplyPatchThatIsCancelledSaysNothingAboutThePatch(t *testing.T) {
	f, h := goldenFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := wantCode(t, f.mgr.ApplyPatch(ctx, h, patchFile(t, addsDone)), CodeWorkspace); err.PatchRefusal() != "" {
		t.Fatalf("refusal %q", err.PatchRefusal())
	}
}

func TestPreflightGoldenAcceptsUncommittedChangesBelowTheRoot(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "a golden proof")
	src := newSource(t)
	sub := filepath.Join(src, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(src, "a.txt"), "changed\n")
	got, err := PreflightGolden(context.Background(), sub, filepath.Join(filepath.Dir(src), "worktrees"))
	if err != nil {
		t.Fatal(err)
	}
	if head := strings.TrimSpace(gitIn(t, src, "rev-parse", "HEAD")); got.Root != src || got.BaseSHA != head {
		t.Fatalf("source %+v, want %s at %s", got, src, head)
	}
}

func TestPreflightGoldenRefusals(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "a golden proof")
	filtered, empty := newSource(t), canonical(t, t.TempDir())
	gitIn(t, filtered, "config", "filter.x.smudge", "cat")
	gitIn(t, empty, "init", "-q")
	for name, tc := range map[string]struct {
		directory string
		code      Code
	}{
		"no repository":   {t.TempDir(), CodeNotRepository},
		"no directory":    {filepath.Join(t.TempDir(), "none"), CodeDirectory},
		"no commit":       {empty, CodeWorkspace},
		"a filter driver": {filtered, CodeFilterDriver},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := PreflightGolden(context.Background(), tc.directory, filepath.Join(t.TempDir(), "worktrees"))
			if refused := wantCode(t, err, tc.code); refused.NotRepository() != (tc.code == CodeNotRepository) {
				t.Fatalf("NotRepository() = %v", refused.NotRepository())
			}
		})
	}
	wantCode(t, requireGoldenPlatform("windows"), CodePlatform)
}

// Golden proofs create and remove worktrees on workers, beside each other.
func TestWorktreesOfOneSourceCanBeCreatedAndRemovedConcurrently(t *testing.T) {
	f := newFixture(t)
	var workers sync.WaitGroup
	for _, node := range []string{"a", "b", "c", "d", "e", "f"} {
		workers.Go(func() {
			h, err := f.mgr.Create(context.Background(), f.pre, "run", node)
			if err == nil {
				err = f.mgr.Remove(context.Background(), h)
			}
			if err != nil {
				t.Errorf("%s: %v", node, err)
			}
		})
	}
	workers.Wait()
	if list := strings.TrimSpace(gitIn(t, f.src, "worktree", "list")); strings.Contains(list, "\n") {
		t.Fatalf("worktrees left:\n%s", list)
	}
}

// Without an exit status of its own Git says nothing about the patch.
func TestApplyPatchWhoseGitIsKilledSaysNothingAboutThePatch(t *testing.T) {
	f, h := goldenFixture(t)
	failingApply(t, "kill -KILL $$")
	if err := wantCode(t, f.mgr.ApplyPatch(context.Background(), h, patchFile(t, addsDone)), CodeApply); err.PatchRefusal() != "" {
		t.Fatalf("refusal %q", err.PatchRefusal())
	}
}

// failingApply puts a git on PATH that runs instead of `git apply`.
func failingApply(t *testing.T, instead string) {
	t.Helper()
	testenv.RequireExecutable(t, "/bin/sh")
	git, err := gitlocate.ResolveGit()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \" $* \" in *\" apply \"*) " + instead + " ;; esac\nexec '" + git + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// A filter driver configured after the worktree was made never runs.
func TestApplyPatchRefusesAFilterDriverConfiguredAfterCreate(t *testing.T) {
	f, h := goldenFixture(t)
	canary := filepath.Join(t.TempDir(), "canary")
	gitIn(t, f.src, "config", "filter.x.smudge", "touch '"+canary+"'; cat")
	writeFile(t, filepath.Join(h.Path(), ".gitattributes"), "* filter=x\n")
	wantCode(t, f.mgr.ApplyPatch(context.Background(), h, patchFile(t, addsDone)), CodeFilterDriver)
	for _, path := range []string{canary, filepath.Join(h.Path(), "done")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("%s: %v", path, err)
		}
	}
}

// roadmap: F1.4c-AC4
func TestPreflightGoldenRefusesSubmodules(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "a golden proof")
	src := newSource(t)
	head := strings.TrimSpace(gitIn(t, src, "rev-parse", "HEAD"))
	gitIn(t, src, "update-index", "--add", "--cacheinfo", "160000,"+head+",module")
	gitIn(t, src, "commit", "-qm", "module")
	_, err := PreflightGolden(context.Background(), src, filepath.Join(t.TempDir(), "worktrees"))
	wantCode(t, err, CodeSubmodule)
}
