//go:build windows

package worktree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// makeJunction creates an NTFS junction, which needs no privilege, and removes
// the link itself, never its target, when the test ends.
func makeJunction(t *testing.T, link, target string) {
	t.Helper()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v: %s", err, out)
	}
	t.Cleanup(func() { _ = os.Remove(link) })
}

// ADR-0082 section 2: a root is judged by where it really is, whatever it is called.
func TestPreflightComparesCanonicalWindowsPaths(t *testing.T) {
	src := newSource(t)
	inner := filepath.Join(src, "inner")
	if err := os.Mkdir(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Dir(src)
	makeJunction(t, filepath.Join(outside, "into"), inner)
	makeJunction(t, filepath.Join(outside, "alias"), src)
	for name, root := range map[string]string{
		"junction into the source": filepath.Join(outside, "into", "wt"),
		"other case":               strings.ToUpper(inner),
		"network name of a drive":  `\\localhost\` + src[:1] + `$` + inner[2:],
	} {
		if _, err := Preflight(context.Background(), src, root); err == nil {
			t.Errorf("%s: %q was accepted", name, root)
		} else {
			wantCode(t, err, CodeWorktreeRoot)
		}
	}
	for name, source := range map[string]string{"junction": filepath.Join(outside, "alias"), "other case": strings.ToLower(src)} {
		got, err := Preflight(context.Background(), source, filepath.Join(outside, "worktrees"))
		if err != nil || got.Root != src {
			t.Errorf("%s: Preflight(%q) = %q, %v; want root %q", name, source, got.Root, err, src)
		}
	}
}

// An agent can create a junction inside its worktree. Whatever Git makes of
// it, no file outside the worktree may be part of the snapshot.
func TestJunctionInAWorktreeCannotStageOutsideFiles(t *testing.T) {
	src := newSource(t)
	outside := filepath.Join(filepath.Dir(src), "outside")
	writeFile(t, filepath.Join(outside, "secret.txt"), "secret\n")
	makeJunction(t, filepath.Join(src, "j"), outside)
	gitIn(t, src, "add", "--all")
	staged := gitIn(t, src, "ls-files", "--stage", "-z")
	followed := strings.Contains(staged, "j/secret.txt")
	t.Logf("git follows a junction: %v", followed)
	if err := rejectFilesBehindLinks(src, []byte(staged)); (err != nil) != followed {
		t.Fatalf("followed=%v, err=%v", followed, err)
	}
	wantCode(t, rejectFilesBehindLinks(src, []byte(stagedEntry+"j/secret.txt\x00")), CodeSnapshot)
}

// roadmap: F3.1-AC8
func TestLinkProbeRefusesRedirectedCachedRoot(t *testing.T) {
	for _, component := range []string{"root", "parent"} {
		t.Run(component, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "cache", "wt")
			manager, err := NewManager(root)
			if err != nil {
				t.Fatal(err)
			}
			path := root
			if component == "parent" {
				path = filepath.Dir(root)
			}
			if err := os.Rename(path, path+".moved"); err != nil {
				t.Fatal(err)
			}
			makeJunction(t, path, path+".moved")
			_, err = (Source{needsLinkProbe: true}).OpenManager(root, manager)
			wantCode(t, err, CodeWorktreeRoot)
		})
	}
}
