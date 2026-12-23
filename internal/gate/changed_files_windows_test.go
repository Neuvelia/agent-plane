package gate

import (
	"context"
	"os"
	"os/exec"
	"testing"
)

// Issue #324 (F1.8): Git for Windows lists nothing below a folder named "dot.",
// so a deny Gate must not report such a workspace as in scope.
func TestChangedFilesScopeDenyNeverGreenBelowARewrittenFolder(t *testing.T) {
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skipf("no git: %v", err)
	}
	for _, sibling := range []string{"", "dot"} {
		t.Run("sibling="+sibling, func(t *testing.T) {
			dir := t.TempDir()
			for _, args := range [][]string{{"init", "-q"}, {"commit", "-q", "--allow-empty", "-m", "base"}} {
				c := exec.Command(gitPath, append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.invalid"}, args...)...)
				c.Dir = dir
				c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
				if out, err := c.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v %s", args, err, out)
				}
			}
			if sibling != "" {
				if err := os.Mkdir(dir+`\`+sibling, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			baseline := captureScope(t, dir)
			folder := `\\?\` + dir + `\dot.`
			if err := os.Mkdir(folder, 0o700); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Remove(folder) })
			if err := os.WriteFile(folder+`\evil.txt`, []byte("new"), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Remove(folder + `\evil.txt`) })
			p, err := CheckChangedFiles(context.Background(), baseline, []string{"src/**"}, "deny", "scope")
			if err == nil {
				t.Fatalf("verdict %s with %d observed files instead of an inspection error", p.Verdict, p.ChangedFiles.ObservedCount)
			}
		})
	}
}

// Issue #324 (F1.8): a folder named with a lone UTF-16 surrogate needs no \\?\
// path to create, and Git lists nothing below it.
func TestChangedFilesScopeDenyNeverGreenBelowANonUnicodeFolder(t *testing.T) {
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skipf("no git: %v", err)
	}
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"commit", "-q", "--allow-empty", "-m", "base"}} {
		c := exec.Command(gitPath, append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.invalid"}, args...)...)
		c.Dir = dir
		c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	baseline := captureScope(t, dir)
	folder := dir + "\\x\xed\xa0\x80"
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(folder+`\evil.txt`, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := CheckChangedFiles(context.Background(), baseline, []string{"src/**"}, "deny", "scope")
	if err == nil {
		t.Fatalf("verdict %s (%s) instead of an inspection error", p.Verdict, p.Reason)
	}
}
